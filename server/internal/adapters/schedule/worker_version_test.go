package schedule

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestWorkerVersionScheduleDrain 的 t 使用真实短计时器触发，验证关闭等待已启动的异步入队收束，禁止新增 tick。
func TestWorkerVersionScheduleDrain(t *testing.T) {
	base := time.Now()
	target := time.Date(2026, 12, 8, 12, 15, 0, 0, time.UTC)
	clock := func() time.Time { return target.Add(-200 * time.Millisecond).Add(time.Since(base)) }
	schedule := NewWorkerVersionSchedule(clock)
	defer schedule.Close()
	started, finished := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	if err := schedule.ScheduleWorkerVersionCheck(context.Background(), 15, func(ctx context.Context) error {
		calls.Add(1)
		close(started)
		<-ctx.Done()
		close(finished)
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Scheduled tick did not start")
	}
	if err := schedule.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	default:
		t.Fatal("Schedule closed before tick drained")
	}
	if err := schedule.Close(); err != nil || calls.Load() != 1 {
		t.Fatalf("Schedule close changed calls: %d %v", calls.Load(), err)
	}
	if err := schedule.ScheduleWorkerVersionCheck(context.Background(), 15, func(context.Context) error { return nil }); err == nil {
		t.Fatal("Closed schedule restarted")
	}
}
