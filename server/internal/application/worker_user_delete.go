package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerUserDeletion 保留用户永久删除的原保护窗口与逐步提交，遇错停止，不添加整体事务或隐式补偿。
type WorkerUserDeletion struct {
	policy ports.WorkerUserDeletePolicy
	store  ports.WorkerUserDeletionStore
	files  ports.WorkerUserDirectories
	events ports.WorkerUserDeletionEvents
	clock  func() time.Time
}

// NewWorkerUserDeletion 借用当前 policy、store、files、events 和本地 clock；不接管混合队列或启动 cron。
func NewWorkerUserDeletion(policy ports.WorkerUserDeletePolicy, store ports.WorkerUserDeletionStore, files ports.WorkerUserDirectories, events ports.WorkerUserDeletionEvents, clock func() time.Time) *WorkerUserDeletion {
	return &WorkerUserDeletion{policy, store, files, events, clock}
}

// HandleWorkerJob 仅处理 backgroundTask/UserDelete；缺失/未到期用户返回原 void，不报告业务 success。
// ctx 取消时不开始下一阶段；job 的 force 仅绕过等待窗口，不改变五目录→相册→用户→广播顺序。
func (s *WorkerUserDeletion) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "UserDelete" {
		return "", errors.New("unsupported worker user deletion job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		ID    string `json:"id"`
		Force bool   `json:"force"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	days, err := s.policy.WorkerUserDeleteDays(ctx)
	if err != nil {
		return "", err
	}
	user, err := s.store.WorkerDeletingUser(ctx, data.ID)
	if err != nil || user == nil {
		return "", err
	}
	if !data.Force {
		cutoff, err := domain.WorkerCalendarBefore(s.clock(), days)
		if err != nil {
			return "", err
		}
		// 原 JS Date 从数据库时间截断到毫秒；不能用微秒边界或 status 代替原 deletedAt 保护。
		if user.DeletedAt == nil || !user.DeletedAt.Truncate(time.Millisecond).Before(cutoff) {
			slog.Warn("Skipped user that was not ready for deletion", "user_id", user.ID)
			return "", nil
		}
	}
	slog.Info("Deleting user", "user_id", user.ID)
	for _, folder := range []ports.WorkerUserFolder{ports.WorkerUserLibrary, ports.WorkerUserUpload, ports.WorkerUserProfile, ports.WorkerUserThumbnails, ports.WorkerUserEncodedVideo} {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := s.files.RemoveWorkerUserFolder(ctx, *user, folder); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.store.DeleteWorkerUserAlbums(ctx, user.ID); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.store.DeleteWorkerUser(ctx, user.ID); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", s.events.NotifyWorkerUserDeleted(ctx, user.ID)
}
