package application

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

// hlsCleanupProbe 验证锁内时钟、先文件后记录、取消及普通错误不取消兄弟会话的编排边界。
type hlsCleanupProbe struct {
	mutex     sync.Mutex
	locked    bool
	cutoff    time.Time
	removed   map[string]bool
	deleted   []string
	fileError error
	cancel    context.CancelFunc
}

// WithWorkerHLSCleanupLock 在 callback 期间标记锁状态，保证回调所有子项结束后才退出。
func (p *hlsCleanupProbe) WithWorkerHLSCleanupLock(_ context.Context, callback func() error) error {
	p.locked = true
	defer func() { p.locked = false }()
	return callback()
}

// ExpiredWorkerHLSSessions 记录 now 并返回两个合成会话；取消测试只返回一个，避免不确定调度。
func (p *hlsCleanupProbe) ExpiredWorkerHLSSessions(_ context.Context, now time.Time) ([]ports.WorkerExpiredHLSSession, error) {
	p.cutoff = now
	result := []ports.WorkerExpiredHLSSession{{ID: "first"}}
	if p.cancel == nil {
		result = append(result, ports.WorkerExpiredHLSSession{ID: "second"})
	}
	return result, nil
}

// RemoveWorkerHLSSessionDirectory 为 first 注入错误；其他目录成功后标记，允许验证顺序而非模拟数据库。
func (p *hlsCleanupProbe) RemoveWorkerHLSSessionDirectory(_ context.Context, session ports.WorkerExpiredHLSSession) error {
	if p.cancel != nil {
		p.cancel()
	}
	if session.ID == "first" && p.fileError != nil {
		return p.fileError
	}
	p.mutex.Lock()
	p.removed[session.ID] = true
	p.mutex.Unlock()
	return nil
}

// DeleteWorkerHLSSession 只允许文件已成功或按原规则忽略 ENOENT 的 id，记录后续删除。
func (p *hlsCleanupProbe) DeleteWorkerHLSSession(_ context.Context, id string) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if !p.removed[id] && !(id == "first" && errors.Is(p.fileError, fs.ErrNotExist)) {
		return errors.New("session deleted before directory removal")
	}
	p.deleted = append(p.deleted, id)
	return nil
}

// TestWorkerHLSCleanupBoundaries 的 t 验证普通失败、缺失、取消、时钟和任务守卫，不替代真实锁/SQL 差分。
func TestWorkerHLSCleanupBoundaries(t *testing.T) {
	failure := errors.New("HLS directory boundary failure")
	for _, mode := range []string{"failure", "missing", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probe := &hlsCleanupProbe{removed: map[string]bool{}}
			switch mode {
			case "failure":
				probe.fileError = failure
			case "missing":
				probe.fileError = fs.ErrNotExist
			case "cancel":
				probe.cancel = cancel
			}
			now := time.Date(2026, 12, 8, 12, 0, 0, 123456000, time.UTC)
			service := NewWorkerHLSCleanup(probe, probe, func() time.Time {
				if !probe.locked {
					t.Error("Clock read before lock acquisition")
				}
				return now
			})
			outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "HlsSessionCleanup"})
			if outcome != "" || probe.locked || !probe.cutoff.Equal(now.Truncate(time.Millisecond)) {
				t.Fatal("Outcome, lock scope or cutoff mismatch")
			}
			if mode == "failure" && (!errors.Is(err, failure) || len(probe.deleted) != 1 || probe.deleted[0] != "second") {
				t.Fatalf("Sibling cleanup lost: %v %v", probe.deleted, err)
			}
			if mode == "missing" && (err != nil || len(probe.deleted) != 2) {
				t.Fatalf("ENOENT not ignored: %v %v", probe.deleted, err)
			}
			if mode == "cancel" && (!errors.Is(err, context.Canceled) || len(probe.deleted) != 0) {
				t.Fatalf("Deletion continued after cancel: %v %v", probe.deleted, err)
			}
		})
	}
	service := NewWorkerHLSCleanup(nil, nil, nil)
	for _, job := range []ports.QueuedJob{{Queue: "other", Name: "HlsSessionCleanup"}, {Queue: "backgroundTask", Name: "FileDelete"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported HLS job accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "HlsSessionCleanup"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Early cancellation lost")
	}
}
