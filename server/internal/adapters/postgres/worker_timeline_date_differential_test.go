package postgres

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	"os"
	"testing"
	"time"
)

// TestWorkerTimelineDateDifferential 仅在专属完整迁移库执行原生固化主体；Node独立读取真实标签、恢复证据与SQL。
func TestWorkerTimelineDateDifferential(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_TIMELINE_DATE_TEST") != "isolated" {
		t.Skip("isolated timeline date runner required")
	}
	var input struct {
		ID, Binary, Root, BackupRoot string
		Attempt, MaxAttempts         int64
		Consumer                     bool
	}
	raw, err := os.ReadFile("/tmp/worker-timeline-date-input.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if input.Root != "/tmp/unimich-worker-timeline-date" {
		t.Fatal("dedicated synthetic root required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 210*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewWorkerTimelineStore(pool)
	media, err := storage.NewMediaFiles(input.Root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	files, err := storage.NewWorkerTimelineFiles(media, input.Binary)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	queue, err := jobqueue.NewTimelineDates(ctx, "127.0.0.1:6379", "", "", 0, client, true)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	handler := application.NewWorkerTimelineDate(store, files, queue, input.BackupRoot)
	data, _ := json.Marshal(map[string]string{"id": input.ID})
	job := ports.QueuedJob{ID: input.ID, Queue: "fork-timeline-date-freeze", Name: "freeze-date", Data: data, Attempt: input.Attempt, MaxAttempts: input.MaxAttempts}
	outcome := ""
	message := ""
	if input.Consumer {
		discovery := application.NewTimelineDates(context.Background(), NewWorkerMediaStore(pool, config.IphoneBackup{}), queue)
		defer discovery.Close()
		discoveryCtx, stopDiscovery := context.WithCancel(ctx)
		discoveryDone := make(chan error, 1)
		go func() { discoveryDone <- discovery.RunWorkerTimelineDiscovery(discoveryCtx) }()

		runCtx, stop := context.WithCancel(ctx)
		consumer, err := jobqueue.NewWorkerTimelineConsumer(ctx, queue, jobqueue.ConsumerOptions{Address: "127.0.0.1:6379"}, func(ctx context.Context, job ports.QueuedJob) error {
			_, e := handler.HandleWorkerJob(ctx, job)
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- consumer.Run(runCtx) }()
		if err = os.WriteFile("/tmp/worker-timeline-date-consumer-ready", []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
		for {
			if _, err = os.Stat("/tmp/worker-timeline-date-consumer-stop"); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(5 * time.Millisecond):
			}
		}
		stopDiscovery()
		if err = <-discoveryDone; err != nil {
			t.Fatal(err)
		}
		stop()
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	} else {
		result, e := handler.HandleWorkerJob(ctx, job)
		outcome = string(result)
		if e != nil {
			message = e.Error()
		}
	}
	encoded, err := json.Marshal(map[string]string{"outcome": outcome, "error": message})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("/tmp/worker-timeline-date-result.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
}

// TestWorkerTimelineDateDisabled 验证停用分支无需数据库或可达Redis，也不创建消费者/五秒巡检器。
func TestWorkerTimelineDateDisabled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer client.Close()
	queue, err := jobqueue.NewTimelineDates(ctx, "127.0.0.1:1", "", "", 0, client, false)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	consumer, err := jobqueue.NewWorkerTimelineConsumer(ctx, queue, jobqueue.ConsumerOptions{Address: "127.0.0.1:1"}, nil)
	if err != nil || consumer != nil {
		t.Fatalf("Disabled consumer connected or started: %v", err)
	}
	discovery := application.NewTimelineDates(ctx, nil, queue)
	defer discovery.Close()
	if err = discovery.RunWorkerTimelineDiscovery(ctx); err != nil {
		t.Fatal(err)
	}
}
