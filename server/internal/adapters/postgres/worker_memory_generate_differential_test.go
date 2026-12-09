package postgres

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
)

// TestWorkerMemoryGenerateAgainstTypeScript 的 t 在专属库重放原源码结果；比较真实记忆、关联及进度，不比较随机 UUID。
// 最小 schema 仅验证本用例关系与约束，不能替代原迁移生成的完整 schema/队列验收。
func TestWorkerMemoryGenerateAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_MEMORY_GENERATE_TEST") != "isolated" {
		t.Skip("Run isolated memory generation harness")
	}
	dsn := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	content, err := os.ReadFile(os.Getenv("UNIMICH_WORKER_MEMORY_GENERATE_REFERENCE"))
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		StateSQL string
		Cases    []struct {
			Name, Setup, Now string
			Steps            []struct {
				Error, Outcome string
				State          any
			}
		}
	}
	if err := json.Unmarshal(content, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 28 {
		t.Fatalf("Incomplete original reference: %d", len(reference.Cases))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	control, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := control.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			// 每个重建 schema 的案例使用新池，避免旧 prepared statement 的缓存结构污染结果。
			pool, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			nowText := fixture.Now
			if nowText == "" {
				nowText = "2026-12-08T12:00:00.123Z"
			}
			now, err := time.Parse(time.RFC3339Nano, nowText)
			if err != nil {
				t.Fatal(err)
			}
			store := NewWorkerMemoryStore(pool)
			service := application.NewWorkerMemoryGenerate(store, func() time.Time { return now }, func() float64 { return 0.25 })
			for repeat, step := range fixture.Steps {
				outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "MemoryGenerate"})
				message := ""
				if err != nil {
					message = err.Error()
				}
				if message != step.Error || string(outcome) != step.Outcome {
					t.Fatalf("Step %d result mismatch: %q %q want %q %q", repeat, outcome, message, step.Outcome, step.Error)
				}
				var state json.RawMessage
				if err := control.QueryRow(ctx, reference.StateSQL).Scan(&state); err != nil {
					t.Fatal(err)
				}
				var actual any
				if err := json.Unmarshal(state, &actual); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(actual, step.State) {
					want, _ := json.Marshal(step.State)
					t.Fatalf("Step %d database mismatch: %s want %s", repeat, state, want)
				}
				var available bool
				if err := control.QueryRow(ctx, "SELECT pg_try_advisory_lock(777)").Scan(&available); err != nil || !available {
					t.Fatalf("Memory lock leaked: %v %v", available, err)
				}
				if _, err := control.Exec(ctx, "SELECT pg_advisory_unlock(777)"); err != nil {
					t.Fatal(err)
				}
				if pool.Stat().AcquiredConns() != 0 {
					t.Fatal("Memory generation leaked pooled connection")
				}
			}
		})
	}
}
