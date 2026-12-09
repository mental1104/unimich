package backup

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countedBackupJobs 记录真实cron的入队调用次数，producer仍执行原BullMQ去重。
type countedBackupJobs struct {
	producer *jobqueue.WorkerDatabaseBackupProducer
	count    atomic.Int64
}

// QueueWorkerDatabaseBackup 在ctx下记录tick并提交原真实DatabaseBackup作业，不设置虚拟终态。
func (p *countedBackupJobs) QueueWorkerDatabaseBackup(ctx context.Context) error {
	p.count.Add(1)
	return p.producer.QueueWorkerDatabaseBackup(ctx)
}

// TestWorkerDatabaseBackupLifecycle 验证独立连接的42领导权、停用/实际tick/暂停/恢复/去重及关闭后的接替。
func TestWorkerDatabaseBackupLifecycle(t *testing.T) {
	_ = loadWorkerDatabaseBackupReference(t)
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	other, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	store, followerStore := postgres.NewWorkerDatabaseBackupStore(pool), postgres.NewWorkerDatabaseBackupStore(other)
	defer store.Close()
	defer followerStore.Close()
	timer, followerTimer := schedule.NewWorkerDatabaseBackupSchedule(nil), schedule.NewWorkerDatabaseBackupSchedule(nil)
	defer timer.Close()
	defer followerTimer.Close()
	producer, err := jobqueue.NewWorkerDatabaseBackupProducer("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	jobs := &countedBackupJobs{producer: producer}
	leader := application.NewWorkerDatabaseBackupLifecycle(store, timer, jobs)
	follower := application.NewWorkerDatabaseBackupLifecycle(followerStore, followerTimer, jobs)
	policy := ports.WorkerDatabaseBackupPolicy{Enabled: false, CronExpression: "* * * * * *", KeepLastAmount: 2}
	if err := leader.Initialize(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if err := follower.Initialize(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if pool.Stat().AcquiredConns() != 1 || other.Stat().AcquiredConns() != 0 {
		t.Fatal("Unexpected backup leadership resource ownership")
	}
	if err := follower.Update(ctx, ports.WorkerDatabaseBackupPolicy{Enabled: true, CronExpression: "not-a-cron"}); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := bullmq.NewQueue("backupDatabase", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	if err := client.FlushDB(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	// pending只回读真实等待作业，Count是独立的cron调用观察，不替代Redis结果。
	pending := func() []any {
		rows, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
		if err != nil {
			t.Fatal(err)
		}
		result := []any{}
		for _, job := range rows {
			opts := backupCanonical(t, job.Opts).(map[string]any)
			result = append(result, map[string]any{"name": job.Name, "data": json.RawMessage(job.Data), "attempts": opts["attempts"], "removeOnComplete": opts["removeOnComplete"], "removeOnFail": false, "deduplication": opts["de"]})
		}
		return result
	}
	wait := func(target int64) {
		deadline := time.Now().Add(6 * time.Second)
		for jobs.count.Load() < target && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if jobs.count.Load() != target {
			t.Fatalf("Backup cron tick count=%d want=%d", jobs.count.Load(), target)
		}
	}
	active := policy
	active.Enabled = true
	if err := leader.Update(ctx, active); err != nil {
		t.Fatal(err)
	}
	wait(2)
	if err := leader.Update(ctx, policy); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if jobs.count.Load() != 2 {
		t.Fatal("Disabled backup cron kept producing")
	}
	initialJobs := pending()
	if len(initialJobs) != 1 {
		t.Fatal("Backup deduplication failed")
	}
	rows, err := queue.Jobs(ctx, 0, -1, true, bullmq.StateWaiting)
	if err != nil {
		t.Fatal(err)
	}
	if err := rows[0].Remove(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := leader.Update(ctx, active); err != nil {
		t.Fatal(err)
	}
	wait(4)
	if err := leader.Update(ctx, policy); err != nil {
		t.Fatal(err)
	}
	resumedJobs := pending()
	if len(resumedJobs) != 1 {
		t.Fatal("Backup deduplication did not recover after remove")
	}
	if err := timer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := follower.Initialize(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if other.Stat().AcquiredConns() != 1 {
		t.Fatal("Backup leader takeover failed")
	}
	if err := followerTimer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := followerStore.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"leader": true, "follower": false, "disabledInitially": true, "initialTicks": 2, "pausedTicks": 2, "resumedTicks": 4, "initialJobs": initialJobs, "resumedJobs": resumedJobs, "takeover": true, "borrowedPoolAlive": true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/tmp/worker-database-backup-go-lifecycle.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("Real backup cron/42 lock/pause/resume/takeover completed")
}
