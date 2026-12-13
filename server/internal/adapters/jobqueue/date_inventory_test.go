package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	"os"
	"testing"
	"time"
)

func TestDateInventoryOwnedRedis(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_QUEUE_TEST_ADDR")
	if addr != "127.0.0.1:6379" {
		t.Skip("owned Valkey required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := redis.NewClient(&redis.Options{Addr: addr, DB: 13})
	defer r.Close()
	if n, err := r.DBSize(ctx).Result(); err != nil || n != 0 {
		t.Fatal("empty database required")
	}
	dates, err := NewTimelineDates(ctx, addr, "", "", 13, r, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dates.Close()
	next := 0
	wait := true
	process := AfterIntakeDate(dates, func(context.Context, string) (bool, error) { return wait, nil }, func(context.Context, ports.QueuedJob) error { next++; return nil })
	job := ports.QueuedJob{Queue: "metadataExtraction", Name: "AssetExtractMetadata", Data: []byte(`{"id":"new-image"}`)}
	for range 2 {
		if !errors.Is(process(ctx, job), errAwaitIntakeDate) || next != 0 {
			t.Fatal("extraction released early")
		}
	}
	if count, e := dates.Pending(ctx); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	wait = false
	if err = process(ctx, job); err != nil || next != 1 {
		t.Fatal(next, err)
	}
	t.Setenv("IMMICH_FORK_CONTENT_INVENTORY_ORDERED", "true")
	q, err := NewContentIndexQueue(addr, "", "", 13)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	plan := func(context.Context) ([]domain.ContentInventoryOrder, error) {
		return []domain.ContentInventoryOrder{{ID: "new-image", Type: "IMAGE"}}, nil
	}
	if err = q.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if err = q.WakeDateInventory(ctx, plan); err != nil {
		t.Fatal(err)
	}
	if state, e := q.Overview(ctx); e != nil || state.Counts["paused"] != 0 || !state.Paused {
		t.Fatal(state, e)
	}
	if err = q.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = q.WakeDateInventory(ctx, plan); err != nil {
			t.Fatal(err)
		}
	}
	if state, e := q.Overview(ctx); e != nil || state.Counts["waiting"] != 1 || state.Counts["waiting-children"] != 0 {
		t.Fatal(state, e)
	}
}

// 使用真实 BullMQ 任务验证等待日期时不耗尽单次尝试，不重复投递元数据。
func TestIntakeDateDelayOwnedRedis(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_QUEUE_TEST_ADDR")
	if addr != "127.0.0.1:6379" {
		t.Skip("owned Valkey required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	defer r.Close()
	if n, err := r.DBSize(ctx).Result(); err != nil || n != 0 {
		t.Fatal("empty database required")
	}
	dates, err := NewTimelineDates(ctx, addr, "", "", 12, r, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dates.Close()
	producer, err := NewMetadata(addr, "", "", 12)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	if _, err = producer.ExtractMetadata(ctx, "date-first", "IMAGE"); err != nil {
		t.Fatal(err)
	}
	delivered := make(chan ports.QueuedJob, 2)
	seen := 0
	gate := AfterIntakeDate(dates, func(context.Context, string) (bool, error) { seen++; return seen == 1, nil }, func(ctx context.Context, j ports.QueuedJob) error { delivered <- j; return nil })
	consumer, err := NewConsumer(ConsumerOptions{Address: addr, Database: 12, Queue: "metadataExtraction", Concurrency: 1}, gate)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- consumer.Run(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case <-ctx.Done():
		t.Fatal("metadata did not resume")
	case j := <-delivered:
		if j.ID != "date-first" || j.Attempt != 1 || seen != 2 {
			t.Fatal("lost metadata identity or attempt", j.ID, j.Attempt, seen)
		}
	}
}
