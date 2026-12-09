package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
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

// sidecarFollowProbe 委托真实 PG/Redis，仅记录原 onDone 可见的类型/派发边界；typed 用于既有 API 包装回归。
type sidecarFollowProbe struct {
	*IdentityStore
	producer           *jobqueue.Metadata
	manual             *jobqueue.ManualJobs
	trace              []string
	enqueueFail, typed bool
}

// WorkerSidecarAssetType 在 ctx 下委托真实类型查询，不缓存前一个业务快照。
func (p *sidecarFollowProbe) WorkerSidecarAssetType(ctx context.Context, id string) (*string, error) {
	p.trace = append(p.trace, "type")
	return p.IdentityStore.WorkerSidecarAssetType(ctx, id)
}

// QueueWorkerSidecarMetadata 对应原 queueAll 进入派发后的强制记账；SQL 失败不能继续生产。
func (p *sidecarFollowProbe) QueueWorkerSidecarMetadata(ctx context.Context, id string, now time.Time) error {
	p.trace = append(p.trace, "dispatch")
	return p.IdentityStore.QueueWorkerSidecarMetadata(ctx, id, now)
}

// QueueWorkerSidecarMetadataTask 在 ctx 下调用真实生产者；明确 enqueueFail 不冒充实际 Redis 故障。
func (p *sidecarFollowProbe) QueueWorkerSidecarMetadataTask(ctx context.Context, id string, payload json.RawMessage, assetType *string) error {
	if p.enqueueFail {
		return errors.New("sidecar follow-up fixture enqueue failure")
	}
	if p.typed {
		var data domain.AssetTaskPayload
		if err := json.Unmarshal(payload, &data); err != nil {
			return err
		}
		return p.manual.EnqueueAssetTasks(ctx, "refresh-metadata", []domain.AssetTaskPayload{data})
	}
	return p.producer.QueueWorkerSidecarMetadataTask(ctx, id, payload, assetType)
}

// TestWorkerSidecarFollowUpProtocolCase 的 t 执行 Node 预置的两次强制派发，逐步比较真实账本、任务选项和失败恢复。
// 仅允许显式隔离 loopback 库；完成后 Node 再回读，不能将此组件对照称作完整 sidecar 消费验收。
func TestWorkerSidecarFollowUpProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_SIDECAR_FOLLOWUP_TEST") != "isolated" {
		t.Skip("Run isolated sidecar follow-up harness")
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
	raw, err := os.ReadFile("/tmp/worker-sidecar-followup-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Name, Job, Outcome, Now string
			Data                    json.RawMessage
			EnqueueFail, Typed      bool
			Steps                   []struct {
				Error string
				Trace []string
				State json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 26 {
		t.Fatal("Incomplete follow-up reference")
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_SIDECAR_FOLLOWUP_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid case index")
	}
	f := reference.Cases[index]
	now, err := time.Parse(time.RFC3339Nano, f.Now)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewMetadata("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	probe := &sidecarFollowProbe{IdentityStore: NewIdentityStore(pool), producer: producer, enqueueFail: f.EnqueueFail, typed: f.Typed}
	if f.Typed {
		background, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		defer background.Close()
		manual, err := jobqueue.NewManualJobs("127.0.0.1:6379", "", "", 0, background)
		if err != nil {
			t.Fatal(err)
		}
		defer manual.Close()
		probe.manual = manual
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := bullmq.NewQueue("metadataExtraction", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	handler := application.NewWorkerSidecarFollowUp(probe, probe, func() time.Time { return now })
	// canonical 保留 NULL、字段、顺序与选项，统一 JSON 数字表示而不掩盖状态差异。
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
		probe.trace = []string{}
		err := handler.AfterWorkerJob(ctx, ports.QueuedJob{Queue: "sidecar", Name: f.Job, Data: f.Data}, domain.WorkerJobOutcome(f.Outcome))
		message := ""
		if err != nil {
			message = err.Error()
		}
		if message != want.Error || !reflect.DeepEqual(probe.trace, want.Trace) {
			t.Fatalf("Follow-up %s step %d error=%q trace=%v want %q %v", f.Name, step, message, probe.trace, want.Error, want.Trace)
		}
		var ledger json.RawMessage
		if err := pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(s)),'[]'::jsonb)FROM(SELECT "assetId","taskName",status,attempts,generation,to_char("queuedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')AS "queuedAt","startedAt" IS NOT NULL AS "hasStarted","completedAt" IS NOT NULL AS "hasCompleted","failedAt" IS NOT NULL AS "hasFailed","updatedAt" IS NOT NULL AS "hasUpdated","errorMessage" FROM fork_asset_task_status ORDER BY "taskName")s`).Scan(&ledger); err != nil {
			t.Fatal(err)
		}
		jobs, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting, bullmq.StatePrioritized, bullmq.StateFailed, bullmq.StateCompleted, bullmq.StateDelayed)
		if err != nil {
			t.Fatal(err)
		}
		items := []any{}
		for _, job := range jobs {
			state, err := job.State(ctx)
			if err != nil {
				t.Fatal(err)
			}
			opts := canonical(job.Opts).(map[string]any)
			priority := opts["priority"]
			if priority == nil {
				priority = float64(0)
			}
			items = append(items, map[string]any{"id": job.ID, "name": job.Name, "data": json.RawMessage(job.Data), "state": string(state), "attemptsMade": job.AttemptsMade, "priority": priority, "attempts": opts["attempts"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false})
		}
		actual := map[string]any{"ledger": ledger, "jobs": items}
		if !reflect.DeepEqual(canonical(actual), canonical(want.State)) {
			t.Fatalf("Follow-up state %s step %d actual=%v want=%v", f.Name, step, canonical(actual), canonical(want.State))
		}
	}
	t.Logf("Follow-up case %s matched two real PG/Redis executions", f.Name)
}
