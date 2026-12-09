package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// smartSearchProducerFault 只注入指定批次的传输故障，其他批次使用真实 BullMQ 生产者。
type smartSearchProducerFault struct {
	producer    *jobqueue.WorkerSmartSearchProducer
	batch, fail int
}

// QueueWorkerSmartSearch 对应原 JobRepository 的批次入队；故障不伪造账本，由业务正常处理。
func (s *smartSearchProducerFault) QueueWorkerSmartSearch(ctx context.Context, ids []string) error {
	s.batch++
	if s.batch == s.fail {
		return errors.New("smart fixture enqueue failure")
	}
	return s.producer.QueueWorkerSmartSearch(ctx, ids)
}

// TestWorkerSmartSearchProtocolCase 执行原服务保存的一例；Node 另行回读 SQL/BullMQ 和真实 multipart。
func TestWorkerSmartSearchProtocolCase(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_SMART_SEARCH_TEST") != "isolated" {
		t.Skip("isolated runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var ref struct {
		Now   string
		Cases []struct {
			Name, Job, Outcome, Error string
			Data                      json.RawMessage
			FailBatch                 int
		}
	}
	raw, err := os.ReadFile("/tmp/worker-smart-search-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(os.Getenv("UNIMICH_WORKER_SMART_SEARCH_CASE"))
	if err != nil || index < 0 || index >= len(ref.Cases) {
		t.Fatal("invalid smart search case")
	}
	f := ref.Cases[index]
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store, err := NewWorkerSmartSearchStore(pool, "vchord", func(ctx context.Context) error { return ctx.Err() }, func() {})
	if err != nil {
		t.Fatal(err)
	}
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{MachineLearningEnabled: true, MachineLearningURL: "http://immich-machine-learning:3003"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := jobqueue.NewWorkerSmartSearchProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	encoder := machinelearning.NewTextEncoder(ctx, nil)
	defer encoder.Close()
	if err = encoder.Configure(domain.MachineLearningEndpoints{Enabled: true, URLs: []string{"http://127.0.0.1:19031/"}}); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, ref.Now)
	if err != nil {
		t.Fatal(err)
	}
	handler := application.NewWorkerSmartSearch(store, info, &smartSearchProducerFault{producer: producer, fail: f.FailBatch}, encoder, func() time.Time { return now })
	outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "smartSearch", Name: f.Job, Data: f.Data})
	message := ""
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			message = pg.Message
		} else {
			message = err.Error()
		}
	}
	// 原 Node/Go 文件系统错误格式不同，只对 ENOENT 归一；业务错误和 PostgreSQL message 必须原样相等。
	if strings.Contains(f.Error, "ENOENT") && os.IsNotExist(err) {
		message = f.Error
	}
	if string(outcome) != f.Outcome || message != f.Error {
		t.Fatalf("SmartSearch %s outcome=%q error=%q want=%q %q", f.Name, outcome, message, f.Outcome, f.Error)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("SmartSearch pool resource leak")
	}
	t.Logf("SmartSearch %s matched original outcome", f.Name)
}
