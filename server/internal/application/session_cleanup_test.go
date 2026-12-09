package application

import (
	"context"
	"errors"
	"testing"
	"time"
)

// sessionCleanupRecorder 记录用例传入的边界，只用于验证时区、取消和错误转交。
type sessionCleanupRecorder struct {
	calls       int
	cutoff, now time.Time
	failure     error
}

// CleanupExpiredSessions 记录参数并返回预设存储错误；返回行数用于验证用例不重写结果。
func (r *sessionCleanupRecorder) CleanupExpiredSessions(_ context.Context, cutoff, now time.Time) (int64, error) {
	r.calls++
	r.cutoff = cutoff
	r.now = now
	return 7, r.failure
}

// TestSessionCleanupCalendarBoundary 覆盖跨夏令时 90 个日历日，避免错误替换为固定小时数。
func TestSessionCleanupCalendarBoundary(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, zone)
	store := &sessionCleanupRecorder{}
	count, err := NewSessionCleanup(store).Run(context.Background(), now)
	want := time.Date(2026, 1, 15, 12, 0, 0, 0, zone)
	if err != nil || count != 7 || !store.cutoff.Equal(want) || !store.now.Equal(now) {
		t.Fatalf("Unexpected cleanup boundary: count=%d err=%v cutoff=%v", count, err, store.cutoff)
	}
	if now.Sub(store.cutoff) == 90*24*time.Hour {
		t.Fatal("Expected daylight saving transition in fixture")
	}
}

// TestSessionCleanupCancellationAndError 验证已取消任务不写库，数据库失败按原错误交给队列层。
func TestSessionCleanupCancellationAndError(t *testing.T) {
	store := &sessionCleanupRecorder{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewSessionCleanup(store).Run(ctx, time.Now()); !errors.Is(err, context.Canceled) || store.calls != 0 {
		t.Fatalf("Cancelled cleanup reached store: %v", err)
	}
	expected := errors.New("database unavailable")
	store.failure = expected
	if _, err := NewSessionCleanup(store).Run(context.Background(), time.Now()); !errors.Is(err, expected) || store.calls != 1 {
		t.Fatalf("Store failure lost: %v", err)
	}
}
