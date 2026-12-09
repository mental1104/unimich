package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// sidecarProbe 使用真实文件/生产者，只记录候选和批次；failBatch 显式注入与原版相同的生产边界故障。
type sidecarProbe struct {
	producer  *jobqueue.Sidecar
	checks    []string
	batches   []int
	failBatch int
}

// WorkerSidecarReadable 在 ctx 下委托实际 R_OK 检查，保留候选访问顺序和重复项。
func (p *sidecarProbe) WorkerSidecarReadable(ctx context.Context, path string) (bool, error) {
	p.checks = append(p.checks, path)
	return (storage.WorkerSidecarFiles{}).WorkerSidecarReadable(ctx, path)
}

// QueueWorkerSidecarChecks 在 ctx 下记录 ids 批次后真实入队；失败保留此前已提交任务，不伪造回滚。
func (p *sidecarProbe) QueueWorkerSidecarChecks(ctx context.Context, ids []string) error {
	p.batches = append(p.batches, len(ids))
	if len(p.batches) == p.failBatch {
		return errors.New("sidecar fixture enqueue failure")
	}
	return p.producer.QueueWorkerSidecarChecks(ctx, ids)
}

// TestWorkerSidecarProtocolCase 的 t 运行 Node 预置的单个真实数据库/文件场景；脚本随后再由 Node 独立回读。
// 只允许专属 loopback 库和显式标记，不消费任何元数据队列，也不访问生产路径。
func TestWorkerSidecarProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_SIDECAR_TEST") != "isolated" {
		t.Skip("Run isolated sidecar harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile("/tmp/worker-sidecar-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Name, Job string
			Data      json.RawMessage
			FailBatch int
			Steps     []struct {
				Outcome, Error string
				Checks         []string
				Batches        []int
				State          json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_SIDECAR_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid sidecar case index")
	}
	f := reference.Cases[index]
	producer, err := jobqueue.NewSidecar("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := bullmq.NewQueue("sidecar", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	probe := &sidecarProbe{producer: producer, failBatch: f.FailBatch}
	handler := application.NewWorkerSidecar(NewIdentityStore(pool), probe, probe)
	// canonical 统一 JSON 数字和嵌套 RawMessage，比较实际持久化内容，不忽略字段或数组顺序。
	canonical := func(value any) any {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded any
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	for step, want := range f.Steps {
		probe.checks = []string{}
		probe.batches = []int{}
		outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "sidecar", Name: f.Job, Data: f.Data})
		message := ""
		if err != nil {
			message = err.Error()
		}
		if string(outcome) != want.Outcome || message != want.Error || !reflect.DeepEqual(probe.checks, want.Checks) || !reflect.DeepEqual(probe.batches, want.Batches) {
			t.Fatalf("Sidecar %s step %d: %q %q checks=%v batches=%v want=%+v", f.Name, step, outcome, message, probe.checks, probe.batches, want)
		}
		var files json.RawMessage
		if err := pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(f)),'[]'::jsonb) FROM (SELECT "assetId",type,path,"isEdited","isProgressive" FROM asset_file ORDER BY "assetId",type,"isEdited")f`).Scan(&files); err != nil {
			t.Fatal(err)
		}
		jobs, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
		if err != nil {
			t.Fatal(err)
		}
		actualJobs := []any{}
		for _, job := range jobs {
			opts := canonical(job.Opts).(map[string]any)
			actualJobs = append(actualJobs, map[string]any{"name": job.Name, "data": json.RawMessage(job.Data), "attempts": opts["attempts"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false})
		}
		actual := map[string]any{"files": files, "jobs": actualJobs}
		if !reflect.DeepEqual(canonical(actual), canonical(want.State)) {
			t.Fatalf("Sidecar persisted state mismatch: %s step %d", f.Name, step)
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Sidecar iteration leaked a database connection")
		}
	}
	t.Logf("Sidecar case %s: two executions and persisted states matched", f.Name)
}
