package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// workerMetadataQueueProbe 保留真实生产者，仅注入与原Node相同的单个add边界错误。
type workerMetadataQueueProbe struct {
	producer *jobqueue.Metadata
	failID   string
}

// QueueWorkerMetadataExtraction 在ctx下真实入队，故障ID使用确定的原始错误文本。
func (p *workerMetadataQueueProbe) QueueWorkerMetadataExtraction(ctx context.Context, id string, data json.RawMessage, kind string) error {
	if id == p.failID {
		return errors.New("metadata fixture enqueue failure")
	}
	return p.producer.QueueWorkerMetadataExtraction(ctx, id, data, kind)
}

// TestWorkerMetadataQueueProtocolCase 在t控制的独立loopback库中执行两次原QueueAll业务；无工具读取或生产访问。
func TestWorkerMetadataQueueProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_METADATA_QUEUE_TEST") != "isolated" {
		t.Skip("Run isolated metadata queue harness")
	}
	cfg, e := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if e != nil {
		t.Fatal(e)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	raw, e := os.ReadFile("/tmp/worker-metadata-queue-original.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference struct {
		Cases []struct {
			Name, FailID string
			Data         json.RawMessage
			Steps        []struct {
				Outcome, Error string
				State          json.RawMessage
			}
		}
	}
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	index, e := strconv.Atoi(os.Getenv("UNIMICH_WORKER_METADATA_QUEUE_CASE"))
	if e != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid metadata case")
	}
	f := reference.Cases[index]
	producer, e := jobqueue.NewMetadata("127.0.0.1:6379", "", "", 0)
	if e != nil {
		t.Fatal(e)
	}
	defer producer.Close()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	q, e := bullmq.NewQueue("metadataExtraction", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	// canonical仅统一JSON数字与RawMessage类型，不舍弃持久化业务字段。
	canonical := func(v any) any {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		var out any
		if e = json.Unmarshal(b, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	handler := application.NewWorkerMetadataQueue(NewIdentityStore(pool), &workerMetadataQueueProbe{producer, f.FailID}, func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 123000000, time.UTC) })
	for step, want := range f.Steps {
		outcome, e := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "metadataExtraction", Name: "AssetExtractMetadataQueueAll", Data: f.Data})
		message := ""
		if e != nil {
			message = e.Error()
		}
		if string(outcome) != want.Outcome || (message != "") != (want.Error != "") {
			t.Fatalf("%s step%d result %s %s want %s %s", f.Name, step, outcome, message, want.Outcome, want.Error)
		}
		if want.Error == "metadata fixture enqueue failure" && message != want.Error {
			t.Fatal(message)
		}
		var tasks json.RawMessage
		if e = pool.QueryRow(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(x)),'[]'::jsonb) FROM(SELECT "assetId","taskName",status,attempts,generation,to_char("queuedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "queuedAt",to_char("startedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "startedAt",to_char("completedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "completedAt",("failedAt" IS NOT NULL) AS failed,"errorMessage" FROM fork_asset_task_status ORDER BY "assetId","taskName")x`).Scan(&tasks); e != nil {
			t.Fatal(e)
		}
		jobs, e := q.Jobs(ctx, 0, -1, true, bullmq.StateWaiting, bullmq.StatePrioritized, bullmq.StateFailed, bullmq.StateCompleted)
		if e != nil {
			t.Fatal(e)
		}
		rows := []map[string]any{}
		for _, j := range jobs {
			opts := canonical(j.Opts).(map[string]any)
			state, e := j.State(ctx)
			if e != nil {
				t.Fatal(e)
			}
			complete := opts["removeOnComplete"]
			if complete == nil {
				complete = false
			}
			failed := opts["removeOnFail"]
			if failed == nil {
				failed = false
			}
			priority := opts["priority"]
			if priority == nil {
				priority = float64(0)
			}
			rows = append(rows, map[string]any{"id": j.ID, "name": j.Name, "data": json.RawMessage(j.Data), "priority": priority, "attempts": opts["attempts"], "removeOnComplete": complete, "removeOnFail": failed, "state": state})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i]["id"].(string) < rows[j]["id"].(string) })
		actual := canonical(map[string]any{"tasks": tasks, "jobs": rows})
		if !reflect.DeepEqual(actual, canonical(want.State)) {
			b, _ := json.Marshal(actual)
			t.Fatalf("%s step%d persisted mismatch actual=%s want=%s", f.Name, step, b, want.State)
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Metadata stream leaked connection")
		}
	}
	t.Logf("Metadata QueueAll %s: two real executions matched", f.Name)
}
