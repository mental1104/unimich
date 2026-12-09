package postgres

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// integrityFixtureJobs 仅在明确的批次注入生产边界失败，其余派发仍交给真实BullMQ适配器。
type integrityFixtureJobs struct {
	*jobqueue.WorkerIntegrityProducer
	calls, fail int
}

// QueueWorkerIntegrity 按调用顺序在fail批次报固定错误；不删除前批已经提交的真实作业。
func (p *integrityFixtureJobs) QueueWorkerIntegrity(ctx context.Context, name string, payload json.RawMessage) error {
	p.calls++
	if p.fail > 0 && p.calls == p.fail {
		return errors.New("synthetic integrity queue failure")
	}
	return p.WorkerIntegrityProducer.QueueWorkerIntegrity(ctx, name, payload)
}

// integrityFixtureFiles 注入一次指定实际文件的部分读取故障，其他所有操作使用生产文件适配。
type integrityFixtureFiles struct {
	storage.WorkerIntegrityFiles
	fault  string
	prefix int
}

// HashWorkerIntegrity 对fault路径真实读prefix字节后报EIO，证明refresh仍比较已读取部分；其他路径正常读取。
func (f integrityFixtureFiles) HashWorkerIntegrity(ctx context.Context, path string) ([]byte, error) {
	if path != f.fault {
		return f.WorkerIntegrityFiles.HashWorkerIntegrity(ctx, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	size := min(max(f.prefix, 0), len(data))
	hash := sha1.Sum(data[:size])
	return hash[:], &os.PathError{Op: "read", Path: path, Err: syscall.EIO}
}

// TestWorkerIntegrityDifferential 在专属环境执行原生完整业务两次重入；状态由独立Node客户端回读比较，不在Go内重写参考算法。
func TestWorkerIntegrityDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_INTEGRITY_TEST") != "isolated" {
		t.Skip("isolated integrity runner required")
	}
	var input struct {
		Job                      ports.QueuedJob
		Root, Now, HashFaultPath string
		HashPrefix, FailQueueAt  int
		TickMS                   int64
		Steps                    int
	}
	raw, err := os.ReadFile("/tmp/worker-integrity-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if input.Root != "/tmp/unimich-worker-integrity" {
		t.Fatal("invalid synthetic integrity root")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	producer, err := jobqueue.NewWorkerIntegrityProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	config, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://127.0.0.1:3003", LogLevel: "log"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, input.Now)
	if err != nil {
		t.Fatal(err)
	}
	var ticks atomic.Int64
	// clock只固定原Date.now的毫秒测试边界，不替换任何存储、文件或业务逻辑。
	clock := func() time.Time { return now.Add(time.Duration((ticks.Add(1)-1)*input.TickMS) * time.Millisecond) }
	jobs := &integrityFixtureJobs{WorkerIntegrityProducer: producer, fail: input.FailQueueAt}
	files := integrityFixtureFiles{fault: input.HashFaultPath, prefix: input.HashPrefix}
	handler := application.NewWorkerIntegrity(store, files, jobs, bus, config, func(folder string) string { return filepath.Join(input.Root, folder) }, clock)
	result := []map[string]any{}
	for step := 0; step < input.Steps; step++ {
		outcome, err := handler.HandleWorkerJob(ctx, input.Job)
		message := ""
		if err != nil {
			message = err.Error()
		}
		result = append(result, map[string]any{"outcome": string(outcome), "error": message})
		// 每次执行后由Node独立回读，避免只比较最后一步而漏掉部分提交。
		encoded, e := json.Marshal(result)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile("/tmp/worker-integrity-result.json", encoded, 0600); e != nil {
			t.Fatal(e)
		}
		if input.Steps > 1 {
			if e = os.WriteFile("/tmp/worker-integrity-step-ready", []byte{byte(step)}, 0600); e != nil {
				t.Fatal(e)
			}
			for {
				_, e = os.Stat("/tmp/worker-integrity-step-continue")
				if e == nil {
					if e = os.Remove("/tmp/worker-integrity-step-continue"); e != nil {
						t.Fatal(e)
					}
					break
				}
				if !os.IsNotExist(e) {
					t.Fatal(e)
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(time.Millisecond):
				}
			}
		}
	}
}
