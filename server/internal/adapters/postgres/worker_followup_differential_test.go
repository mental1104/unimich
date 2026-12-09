package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// TestWorkerFollowUpDifferential 仅在本轮专属容器组合全部真实onDone适配；不替换SQL、生产者或通知。
// t记录装配错误；业务错误与SQLSTATE写入文件供独立Node核验，关闭资源后才让父进程回读终态。
func TestWorkerFollowUpDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_FOLLOWUP_TEST") != "isolated" {
		t.Skip("isolated follow-up runner required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var input struct {
		Job                                    ports.QueuedJob
		Outcome                                domain.WorkerJobOutcome
		EncodeEnabled, ExperimentalHLS, Closed bool
		Steps                                  int
	}
	raw, err := os.ReadFile("/tmp/worker-followup-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewIdentityStore(pool)
	jobs, err := jobqueue.NewWorkerFollowUpProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	metadata, err := jobqueue.NewMetadata("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer metadata.Close()
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	follow, err := application.NewWorkerFollowUp(store, jobs, bus, application.NewWorkerSidecarFollowUp(store, metadata, time.Now), input.EncodeEnabled, input.ExperimentalHLS)
	if err != nil {
		t.Fatal(err)
	}
	if input.Closed {
		_ = jobs.Close()
	}
	results := []map[string]string{}
	for n := 0; n < input.Steps; n++ {
		err = follow.AfterWorkerJob(ctx, input.Job, input.Outcome)
		result := map[string]string{"error": "", "sqlState": ""}
		if err != nil {
			result["error"] = err.Error()
			var sql *pgconn.PgError
			if errors.As(err, &sql) {
				result["sqlState"] = sql.Code
			}
		}
		results = append(results, result)
	}
	raw, err = json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-followup-result.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
}
