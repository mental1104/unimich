package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// IphonePreparation 管理原指纹队列控制面，不拥有指纹计算、原片写入或后台接续循环。
type IphonePreparation struct {
	store          ports.IphonePreparationStore
	queue          ports.IphonePreparationQueue
	libraryID      string
	uploadsEnabled bool
}

// NewIphonePreparation 借用 store/queue，libraryID 为空表示未配置；uploads 只描述原上传开关，不改变它。
func NewIphonePreparation(store ports.IphonePreparationStore, queue ports.IphonePreparationQueue, libraryID string, uploads bool) *IphonePreparation {
	return &IphonePreparation{store: store, queue: queue, libraryID: libraryID, uploadsEnabled: uploads}
}

// Progress 在 ctx 下按原顺序读取队列再查询数据库；失败/执行中优先于暂停，避免结束前计数与结束后状态混配。
func (s *IphonePreparation) Progress(ctx context.Context) (domain.IphonePreparationProgress, error) {
	out := domain.IphonePreparationProgress{State: "disabled", Batch: nil}
	if s.libraryID == "" || !s.queue.Enabled() {
		return out, nil
	}
	paused, e := s.queue.Paused(ctx)
	if e != nil {
		return out, e
	}
	job, e := s.queue.Job(ctx, s.libraryID)
	if e != nil {
		return out, e
	}
	control, e := s.queue.Control(ctx, s.libraryID)
	if e != nil {
		return out, e
	}
	counts, e := s.store.IphonePreparationCounts(ctx, s.libraryID)
	if e != nil {
		return out, e
	}
	out = domain.IphonePreparationProgress{Enabled: true, UploadsEnabled: s.uploadsEnabled, Continuous: control.Enabled && counts.Pending > 0, IphonePreparationCounts: counts, State: "idle", Batch: job.Batch}
	switch {
	case job.State == "failed":
		out.State = "failed"
	case job.State == "active":
		out.State = "running"
	case paused:
		out.State = "paused"
	case job.State == "waiting" || job.State == "delayed" || (control.Enabled && counts.Pending > 0):
		out.State = "queued"
	case counts.Pending == 0:
		out.State = "completed"
	}
	return out, nil
}

// Command 在 ctx 下按原锁串行修改 command 和 limit；已生效变更不因后续状态读取失败而伪造回滚。
// start 为单批，continue 持续；resume 沿用已启用接续的上限；retry 不隐式改写模式。
func (s *IphonePreparation) Command(ctx context.Context, command string, limit int) (domain.IphonePreparationProgress, error) {
	var out domain.IphonePreparationProgress
	if s.libraryID == "" || !s.queue.Enabled() {
		return out, &domain.Fault{Kind: domain.Invalid, Message: "Fingerprint preparation is not configured"}
	}
	e := s.store.WithIphonePreparationLock(ctx, func() error {
		if command == "pause" {
			if err := s.queue.Pause(ctx); err != nil {
				return err
			}
			var err error
			out, err = s.Progress(ctx)
			return err
		}
		control, err := s.queue.Control(ctx, s.libraryID)
		if err != nil {
			return err
		}
		job, err := s.queue.Job(ctx, s.libraryID)
		if err != nil {
			return err
		}
		if command == "retry" {
			if !job.Exists || job.State != "failed" {
				return &domain.Fault{Kind: domain.Conflict, Message: "No failed fingerprint batch to retry"}
			}
			if err = s.queue.Retry(ctx, s.libraryID); err != nil {
				return err
			}
		} else {
			if job.State == "failed" {
				return &domain.Fault{Kind: domain.Conflict, Message: "Retry the failed fingerprint batch explicitly"}
			}
			if command == "start" || command == "continue" {
				if err = s.queue.SetControl(ctx, s.libraryID, command == "continue", limit); err != nil {
					return err
				}
			}
			if command == "resume" && control.Enabled {
				limit = control.Limit
			}
			// 原消费者可在控制锁外完成批次；按原 enqueueBatch 再读一次，避免保留已完成的旧任务。
			job, err = s.queue.Job(ctx, s.libraryID)
			if err != nil {
				return err
			}
			// 固定 ID 的未完成任务原样保留，只删除明确完成的旧批次。
			if !job.Exists || job.State == "completed" {
				if job.Exists {
					if err = s.queue.Remove(ctx, s.libraryID); err != nil {
						return err
					}
				}
				if err = s.queue.Add(ctx, s.libraryID, limit); err != nil {
					return err
				}
			}
		}
		if err = s.queue.Resume(ctx); err != nil {
			return err
		}
		out, err = s.Progress(ctx)
		return err
	})
	return out, e
}
