package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/adapters/versioncheck"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// versionBootstrapFixture 保存原源码生成的启动轨迹/历史和明确端口故障，版本检查 HTTP 本身不在本测试重复执行。
type versionBootstrapFixture struct {
	Name, Setup, Table, Error, CheckOutcome                                          string
	Index                                                                            int
	NoLeader, LeaderError, CheckError, CronError, ReadError, WriteError, MemoryError bool
	Random                                                                           *float64
	Trace                                                                            [][]string
	Versions                                                                         []string
}

// versionBootstrapBoundary 委托真实 PG 与队列，只记录调用并对明确配置的边界注入失败。
type versionBootstrapBoundary struct {
	fixture versionBootstrapFixture
	store   *WorkerVersionStore
	jobs    *jobqueue.Background
	trace   [][]string
	ticks   []func(context.Context) error
}

// TryWorkerVersionLeadership 记录 ctx 下的争锁，非故障时执行真实 800 尝试锁。
func (b *versionBootstrapBoundary) TryWorkerVersionLeadership(ctx context.Context) (bool, error) {
	b.trace = append(b.trace, []string{"leader"})
	if b.fixture.LeaderError {
		return false, errors.New("version bootstrap leadership failure")
	}
	return b.store.TryWorkerVersionLeadership(ctx)
}

// WithWorkerVersionHistoryLock 记录历史临界区并委托真实 500 锁执行 callback。
func (b *versionBootstrapBoundary) WithWorkerVersionHistoryLock(ctx context.Context, callback func() error) error {
	b.trace = append(b.trace, []string{"history-lock"})
	return b.store.WithWorkerVersionHistoryLock(ctx, callback)
}

// LatestWorkerVersion 记录读取并返回真实历史；缺失/SQL 失败不伪造为当前版本。
func (b *versionBootstrapBoundary) LatestWorkerVersion(ctx context.Context) (*string, error) {
	b.trace = append(b.trace, []string{"read"})
	return b.store.LatestWorkerVersion(ctx)
}

// AppendWorkerVersion 在 ctx 下记录 version 并实际提交，不在测试端补偿或模拟成功。
func (b *versionBootstrapBoundary) AppendWorkerVersion(ctx context.Context, version string) error {
	b.trace = append(b.trace, []string{"append", version})
	return b.store.AppendWorkerVersion(ctx, version)
}

// HandleWorkerJob 是首次版本检查的明确边界；真实检查业务另有 47 场景及 HTTP/Redis 验证。
func (b *versionBootstrapBoundary) HandleWorkerJob(_ context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "VersionCheck" {
		return "", errors.New("unexpected bootstrap check job")
	}
	b.trace = append(b.trace, []string{"check"})
	if b.fixture.CheckError {
		return "", errors.New("version bootstrap check failure")
	}
	if b.fixture.CheckOutcome != "" {
		return domain.WorkerJobOutcome(b.fixture.CheckOutcome), nil
	}
	return domain.WorkerJobSkipped, nil
}

// ScheduleWorkerVersionCheck 记录 minute 表达式与 tick；真实下一时刻及关闭分别测试，不在此等待一小时。
func (b *versionBootstrapBoundary) ScheduleWorkerVersionCheck(_ context.Context, minute int, tick func(context.Context) error) error {
	b.trace = append(b.trace, []string{"schedule", fmt.Sprintf("%d * * * *", minute)})
	if b.fixture.CronError {
		return errors.New("version bootstrap cron failure")
	}
	b.ticks = append(b.ticks, tick)
	return nil
}

// QueueWorkerVersionCheck 在 ctx 下实际向专属 Redis 库排任务，之后交由独立 Node 检查 wire 数据。
func (b *versionBootstrapBoundary) QueueWorkerVersionCheck(ctx context.Context) error {
	b.trace = append(b.trace, []string{"queue", "VersionCheck"})
	return b.jobs.QueueWorkerVersionCheck(ctx)
}

// QueueWorkerMemoryGeneration 记录升级补建，注入失败时保留已写入历史，正常时使用真实生产者。
func (b *versionBootstrapBoundary) QueueWorkerMemoryGeneration(ctx context.Context) error {
	b.trace = append(b.trace, []string{"queue", "MemoryGenerate"})
	if b.fixture.MemoryError {
		return errors.New("version bootstrap memory enqueue failure")
	}
	return b.jobs.QueueWorkerMemoryGeneration(ctx)
}

// TestWorkerVersionBootstrapAgainstTypeScript 的 t 重放真实历史/锁/任务生产，比较原启动顺序及部分提交。
func TestWorkerVersionBootstrapAgainstTypeScript(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_VERSION_BOOTSTRAP_TEST") != "isolated" {
		t.Skip("Run isolated version bootstrap harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	raw, err := os.ReadFile(os.Getenv("UNIMICH_WORKER_VERSION_BOOTSTRAP_REFERENCE"))
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases     []versionBootstrapFixture
		CronCases []struct {
			Zone, After, Next string
			Minute            int
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 30 || len(reference.CronCases) != 51 {
		t.Fatalf("Incomplete bootstrap reference: %d %d", len(reference.Cases), len(reference.CronCases))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	control, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			if _, err := control.Exec(ctx, fixture.Setup); err != nil {
				t.Fatal(err)
			}
			if fixture.NoLeader {
				if _, err := control.Exec(ctx, "SELECT pg_advisory_lock(800)"); err != nil {
					t.Fatal(err)
				}
				defer control.Exec(ctx, "SELECT pg_advisory_unlock(800)")
			}
			pool, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			store := NewWorkerVersionStore(pool)
			defer store.Close()
			jobs, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", fixture.Index)
			if err != nil {
				t.Fatal(err)
			}
			defer jobs.Close()
			rules, err := versioncheck.NewRules()
			if err != nil {
				t.Fatal(err)
			}
			boundary := &versionBootstrapBoundary{fixture: fixture, store: store, jobs: jobs, trace: [][]string{}}
			random := 0.25
			if fixture.Random != nil {
				random = *fixture.Random
			}
			bootstrap := application.NewWorkerVersionBootstrap("3.4.2", boundary, boundary, rules, boundary, boundary, func() float64 { return random })
			err = bootstrap.Bootstrap(ctx)
			message := ""
			if err != nil {
				message = err.Error()
			}
			for _, tick := range boundary.ticks {
				if err := tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if message != fixture.Error || !reflect.DeepEqual(boundary.trace, fixture.Trace) {
				t.Fatalf("Bootstrap mismatch: %q %v want %q %v", message, boundary.trace, fixture.Error, fixture.Trace)
			}
			rows, err := control.Query(ctx, "SELECT version FROM "+fixture.Table+" ORDER BY \"createdAt\" DESC")
			if err != nil {
				t.Fatal(err)
			}
			versions := []string{}
			for rows.Next() {
				var version string
				if err := rows.Scan(&version); err != nil {
					t.Fatal(err)
				}
				versions = append(versions, version)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(versions, fixture.Versions) {
				t.Fatalf("History mismatch: %v want %v", versions, fixture.Versions)
			}
			var available bool
			if err := control.QueryRow(ctx, "SELECT pg_try_advisory_lock(500)").Scan(&available); err != nil || !available {
				t.Fatalf("History lock leaked: %v %v", available, err)
			}
			if _, err := control.Exec(ctx, "SELECT pg_advisory_unlock(500)"); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			if pool.Stat().AcquiredConns() != 0 {
				t.Fatal("Version bootstrap leaked connection")
			}
		})
	}
	for _, fixture := range reference.CronCases {
		t.Run(fmt.Sprintf("cron/%s/%d/%s", fixture.Zone, fixture.Minute, fixture.After), func(t *testing.T) {
			zone, err := time.LoadLocation(fixture.Zone)
			if err != nil {
				t.Fatal(err)
			}
			after, err := time.Parse(time.RFC3339Nano, fixture.After)
			if err != nil {
				t.Fatal(err)
			}
			want, err := time.Parse(time.RFC3339Nano, fixture.Next)
			if err != nil {
				t.Fatal(err)
			}
			got, err := schedule.NextWorkerVersionTick(after.In(zone), fixture.Minute)
			if err != nil || !got.Equal(want) {
				t.Fatalf("Cron next mismatch: %v %v want %v", got, err, want)
			}
		})
	}
}
