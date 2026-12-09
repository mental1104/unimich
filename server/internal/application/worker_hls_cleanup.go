package application

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerHLSCleanup 实现原 HlsSessionCleanup 的过期缓存清理；不替代转码/心跳/进程结束等其余职责。
type WorkerHLSCleanup struct {
	store ports.WorkerHLSCleanupStore
	files ports.WorkerHLSDirectories
	clock func() time.Time
}

// NewWorkerHLSCleanup 借用 store/files 与 clock，不启动本地会话表、定时器或队列消费者。
func NewWorkerHLSCleanup(store ports.WorkerHLSCleanupStore, files ports.WorkerHLSDirectories, clock func() time.Time) *WorkerHLSCleanup {
	return &WorkerHLSCleanup{store, files, clock}
}

// HandleWorkerJob 仅处理 backgroundTask/HlsSessionCleanup；取得锁后读取当前时刻，按 expiresAt<=now 筛选。
// 每个 session 先删目录再删记录，普通错误不取消其他已启动会话；全部收束后释放锁，保留原 void 返回。
func (s *WorkerHLSCleanup) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "HlsSessionCleanup" {
		return "", errors.New("unsupported worker HLS cleanup job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	err := s.store.WithWorkerHLSCleanupLock(ctx, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		sessions, err := s.store.ExpiredWorkerHLSSessions(ctx, s.clock().Truncate(time.Millisecond))
		if err != nil {
			return err
		}
		var tasks sync.WaitGroup
		var mutex sync.Mutex
		var first error
		for _, session := range sessions {
			if err := ctx.Err(); err != nil {
				mutex.Lock()
				if first == nil {
					first = err
				}
				mutex.Unlock()
				break
			}
			tasks.Add(1)
			go func(session ports.WorkerExpiredHLSSession) {
				defer tasks.Done()
				err := s.files.RemoveWorkerHLSSessionDirectory(ctx, session)
				if errors.Is(err, fs.ErrNotExist) {
					slog.Warn("Session dir does not exist", "session_id", session.ID)
					err = nil
				}
				if err == nil {
					err = ctx.Err()
				}
				if err == nil {
					err = s.store.DeleteWorkerHLSSession(ctx, session.ID)
				}
				if err != nil {
					mutex.Lock()
					if first == nil {
						first = err
					}
					mutex.Unlock()
				}
			}(session)
		}
		tasks.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return first
	})
	return "", err
}
