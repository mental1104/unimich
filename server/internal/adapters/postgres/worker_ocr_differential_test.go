package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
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

// ocrQueueProbe 委托真实原生队列；failBatch 仅注入明确指定的生产边界失败。
type ocrQueueProbe struct {
	producer             *jobqueue.WorkerOCRProducer
	batch, failBatch     int
	workflowQueueFailure bool
}

// QueueWorkerOCR 在 ctx 下生产 ids；只在指定批次报告与原 Node 相同的端口故障。
func (p *ocrQueueProbe) QueueWorkerOCR(ctx context.Context, ids []string) error {
	p.batch++
	if p.batch == p.failBatch {
		return errors.New("ocr fixture enqueue failure")
	}
	return p.producer.QueueWorkerOCR(ctx, ids)
}

// TestWorkerOCRProtocolCase 在专属 loopback PostgreSQL/Valkey 与真实模型 HTTP 服务上对照原方法两次执行。
func TestWorkerOCRProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_OCR_TEST") != "isolated" {
		t.Skip("Run isolated OCR harness")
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
	raw, err := os.ReadFile("/tmp/worker-ocr-original.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		StateSQL string
		Cases    []struct {
			Name, Job, Now                              string
			Data                                        json.RawMessage
			FailBatch                                   int
			Failover, Reconfigure, WorkflowQueueFailure bool
			Steps                                       []struct {
				Outcome, Error string
				State          json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 32 {
		t.Fatal("Incomplete OCR reference")
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_OCR_CASE"))
	if err != nil || index < 0 || index >= len(reference.Cases) {
		t.Fatal("Invalid OCR case")
	}
	f := reference.Cases[index]
	now, err := time.Parse(time.RFC3339Nano, f.Now)
	if err != nil {
		t.Fatal(err)
	}
	store := NewIdentityStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://immich-machine-learning:3003"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewWorkerOCRProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	probe := &ocrQueueProbe{producer: producer, failBatch: f.FailBatch, workflowQueueFailure: f.WorkflowQueueFailure}
	base := os.Getenv("UNIMICH_WORKER_OCR_MODEL_URL")
	urls := []string{base}
	if f.Failover {
		urls = []string{base + "bad/", base}
	}
	model := machinelearning.NewTextEncoder(ctx, nil)
	defer model.Close()
	if err := model.Configure(domain.MachineLearningEndpoints{Enabled: true, URLs: urls}); err != nil {
		t.Fatal(err)
	}
	events := application.NewWorkerOCRWorkflowEvents(NewWorkerMediaStore(pool, config.IphoneBackup{}), probe)
	handler := application.NewWorkerOCR(store, info, model, probe, events, func() time.Time { return now })
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queues := map[string]*bullmq.Queue{}
	for _, name := range []string{"ocr", "workflow"} {
		queue, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
		if err != nil {
			t.Fatal(err)
		}
		defer queue.Close()
		queues[name] = queue
	}
	// canonical 对齐 JSON 数值和嵌套 raw；不忽略数据库、坐标、文本或作业选项差异。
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
		probe.batch = 0
		outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "ocr", Name: f.Job, Data: f.Data})
		if string(outcome) != want.Outcome || (err != nil) != (want.Error != "") {
			t.Fatalf("OCR %s step %d outcome=%q err=%v want=%+v", f.Name, step, outcome, err, want)
		}
		// 文件缺失的操作系统包装前缀因语言而异；其余数据库故障必须保持原错误正文。
		if want.Error != "" && f.Name != "single-missing-file" && configurationError(err) != want.Error {
			t.Fatalf("OCR error mismatch %s: got=%q want=%q", f.Name, configurationError(err), want.Error)
		}
		// 不把不同语言文件/HTTP异常的文字当协议；SQL的最终状态和是否失败仍必须独立完全一致。
		var state map[string]any
		var stateRaw []byte
		if err := pool.QueryRow(ctx, reference.StateSQL).Scan(&stateRaw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(stateRaw, &state); err != nil {
			t.Fatal(err)
		}
		for name, queue := range queues {
			jobs, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
			if err != nil {
				t.Fatal(err)
			}
			items := []any{}
			for _, job := range jobs {
				opts := canonical(job.Opts).(map[string]any)
				items = append(items, map[string]any{"name": job.Name, "data": json.RawMessage(job.Data), "attempts": opts["attempts"], "backoff": opts["backoff"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false})
			}
			key := name
			if name == "ocr" {
				key = "jobs"
			}
			state[key] = items
		}
		if !reflect.DeepEqual(canonical(state), canonical(want.State)) {
			got, _ := json.Marshal(state)
			t.Fatalf("OCR state mismatch %s step %d\ngot=%s\nwant=%s", f.Name, step, got, want.State)
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("OCR leaked pool resources")
		}
		if step == 0 && f.Reconfigure {
			if _, err := pool.Exec(ctx, `UPDATE system_metadata SET value='{"machineLearning":{"enabled":false}}'::jsonb`); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("OCR %s matched two real SQL/HTTP/Redis executions", f.Name)
}

// QueueWorkerOCRWorkflows 在 ctx 下委托一次真实批量生产，只在明确指定的端口故障场景拒绝整批。
func (p *ocrQueueProbe) QueueWorkerOCRWorkflows(ctx context.Context, ids []string, assetID, trigger string) error {
	if p.workflowQueueFailure {
		return errors.New("ocr fixture workflow enqueue failure")
	}
	return p.producer.QueueWorkerOCRWorkflows(ctx, ids, assetID, trigger)
}
