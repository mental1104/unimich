package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// duplicateProbe 委托真实存储/配置/生产者，记录原服务边界；只有 failBatch 是明确的入队端口故障。
type duplicateProbe struct {
	*WorkerDuplicateStore
	info                    *application.ServerInfo
	producer                *jobqueue.DuplicateDetection
	trace                   [][]any
	reads, batch, failBatch int
}

// WithWorkerDuplicateLock 记录原 1000 边界后取得真实会话锁。
func (p *duplicateProbe) WithWorkerDuplicateLock(ctx context.Context, callback func() error) error {
	p.trace = append(p.trace, []any{"lock", 1000})
	return p.WorkerDuplicateStore.WithWorkerDuplicateLock(ctx, callback)
}

// ServerMetadata 记录实际缓存穿透，不将每个 withCache 请求都当作数据库读取。
func (p *duplicateProbe) ServerMetadata(ctx context.Context, key string) (json.RawMessage, error) {
	p.reads++
	return p.IdentityStore.ServerMetadata(ctx, key)
}

// WorkerDuplicatePolicy 在 ctx 下委托完整 ServerInfo 合并/缓存，保留源调用顺序。
func (p *duplicateProbe) WorkerDuplicatePolicy(ctx context.Context, cached bool) (ports.WorkerDuplicatePolicy, error) {
	p.trace = append(p.trace, []any{"config", cached})
	return p.info.WorkerDuplicatePolicy(ctx, cached)
}

// SearchWorkerDuplicates 使用真实 vector 事务，不模拟邻近列表或距离排序。
func (p *duplicateProbe) SearchWorkerDuplicates(ctx context.Context, asset ports.WorkerDuplicateAsset, distance float64) ([]ports.WorkerDuplicateCandidate, error) {
	p.trace = append(p.trace, []any{"search", distance})
	return p.WorkerDuplicateStore.SearchWorkerDuplicates(ctx, asset, distance)
}

// MergeWorkerDuplicates 记录原参数后提交真实分组合并，触发器失败不伪造回滚后的成功。
func (p *duplicateProbe) MergeWorkerDuplicates(ctx context.Context, target string, ids, groups []string) error {
	p.trace = append(p.trace, []any{"merge", target, ids, groups})
	return p.WorkerDuplicateStore.MergeWorkerDuplicates(ctx, target, ids, groups)
}

// ClearWorkerDuplicate 在 ctx 下真实清除原组引用。
func (p *duplicateProbe) ClearWorkerDuplicate(ctx context.Context, id string) error {
	p.trace = append(p.trace, []any{"clear", id})
	return p.WorkerDuplicateStore.ClearWorkerDuplicate(ctx, id)
}

// MarkWorkerDuplicatesDetected 记录精确被更新的 ID 列表，不把整个合并组都标记为已检测。
func (p *duplicateProbe) MarkWorkerDuplicatesDetected(ctx context.Context, ids []string, now time.Time) error {
	p.trace = append(p.trace, []any{"mark", ids})
	return p.WorkerDuplicateStore.MarkWorkerDuplicatesDetected(ctx, ids, now)
}

// QueueWorkerDuplicateTasks 对应进入原 queueAll 的批次，先记录再真实写账本。
func (p *duplicateProbe) QueueWorkerDuplicateTasks(ctx context.Context, ids []string, now time.Time) error {
	p.batch++
	p.trace = append(p.trace, []any{"batch", len(ids)})
	return p.WorkerDuplicateStore.QueueWorkerDuplicateTasks(ctx, ids, now)
}

// QueueWorkerDuplicateDetections 在 ctx 下正常调用真实生产者；故障标记只替代指定批次的生产边界。
func (p *duplicateProbe) QueueWorkerDuplicateDetections(ctx context.Context, ids []string) error {
	if p.failBatch == p.batch {
		return errors.New("duplicate fixture enqueue failure")
	}
	return p.producer.QueueWorkerDuplicateDetections(ctx, ids)
}

// TestWorkerDuplicatesProtocolCase 的 t 对照原服务两次执行、真实向量/SQL/队列终态，并由独立 Node 再回读。
func TestWorkerDuplicatesProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_DUPLICATES_TEST") != "isolated" {
		t.Skip("Run isolated duplicate detection harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	control, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	raw, err := os.ReadFile("/tmp/worker-duplicates-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		StateSQL string
		Cases    []struct {
			Name, Job, Now    string
			Data              json.RawMessage
			Probes, FailBatch int
			Reconfigure       bool
			Steps             []struct {
				Outcome, Error string
				Trace          [][]any
				ConfigReads    int
				State          json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 42 {
		t.Fatal("Incomplete duplicate reference")
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_DUPLICATES_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid duplicate case")
	}
	f := reference.Cases[index]
	now, err := time.Parse(time.RFC3339Nano, f.Now)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewWorkerDuplicateStore(pool, func() int { return f.Probes })
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewDuplicateDetection("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	probe := &duplicateProbe{WorkerDuplicateStore: store, producer: producer, failBatch: f.FailBatch}
	info, err := application.NewServerInfo(probe, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://immich-machine-learning:3003"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	probe.info = info
	handler := application.NewWorkerDuplicates(probe, probe, probe, func() time.Time { return now }, func() (string, error) {
		probe.trace = append(probe.trace, []any{"uuid"})
		return "30000000-0000-4000-8000-000000000099", nil
	})
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := bullmq.NewQueue("duplicateDetection", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	// canonical 统一 JSON 数字/嵌套 raw 值，保留所有字段、空值和数组顺序。
	canonical := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for step, want := range f.Steps {
		probe.trace = [][]any{}
		probe.reads = 0
		probe.batch = 0
		outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "duplicateDetection", Name: f.Job, Data: f.Data})
		message := configurationError(err)
		if string(outcome) != want.Outcome || message != want.Error || probe.reads != want.ConfigReads || !reflect.DeepEqual(canonical(probe.trace), canonical(want.Trace)) {
			t.Fatalf("Duplicate %s step %d: %q %q reads=%d trace=%v want=%+v", f.Name, step, outcome, message, probe.reads, canonical(probe.trace), want)
		}
		var unlocked bool
		if err := control.QueryRow(ctx, "SELECT pg_try_advisory_lock(1000)").Scan(&unlocked); err != nil || !unlocked {
			t.Fatalf("1000 lock leaked: %v %v", unlocked, err)
		}
		if _, err := control.Exec(ctx, "SELECT pg_advisory_unlock(1000)"); err != nil {
			t.Fatal(err)
		}
		var state map[string]any
		var stateRaw []byte
		if err := pool.QueryRow(ctx, reference.StateSQL).Scan(&stateRaw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(stateRaw, &state); err != nil {
			t.Fatal(err)
		}
		jobs, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
		if err != nil {
			t.Fatal(err)
		}
		items := []any{}
		for _, job := range jobs {
			opts := canonical(job.Opts).(map[string]any)
			items = append(items, map[string]any{"name": job.Name, "data": json.RawMessage(job.Data), "attempts": opts["attempts"], "backoff": opts["backoff"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false})
		}
		state["jobs"] = items
		if !reflect.DeepEqual(canonical(state), canonical(want.State)) {
			t.Fatalf("Duplicate persisted state mismatch %s step %d", f.Name, step)
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Duplicate store leaked pool resources")
		}
		if step == 0 && f.Reconfigure {
			if _, err := pool.Exec(ctx, `UPDATE system_metadata SET value='{"machineLearning":{"enabled":false}}'::jsonb`); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("Duplicate case %s matched two real vector/SQL/Redis executions", f.Name)
}
