package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// WorkerAssetDeletion 实现原 AssetDelete：叠放、资产、用量、事件、Live Photo 和文件任务依次执行。
// 物理文件删除留给 FileDelete；不以新事务隐藏原部分提交和重试行为。
type WorkerAssetDeletion struct {
	store         ports.WorkerAssetDeletionStore
	jobs          ports.WorkerAssetDeletionJobs
	notifications ports.WorkerAssetDeletionNotifications
	clock         func() time.Time
}

// NewWorkerAssetDeletion 借用 store/jobs/notifications 与毫秒时钟 clock，所有资源由进程装配层关闭。
func NewWorkerAssetDeletion(store ports.WorkerAssetDeletionStore, jobs ports.WorkerAssetDeletionJobs, notifications ports.WorkerAssetDeletionNotifications, clock func() time.Time) *WorkerAssetDeletion {
	return &WorkerAssetDeletion{store: store, jobs: jobs, notifications: notifications, clock: clock}
}

// workerDeletionPaths 按原类型/编辑顺序取每类首条，保留重复路径；physical 且无 backup 才加 sidecar/原片。
// asset 是删除前快照，返回新切片，空结果也编码成 [] 而非 null。
func workerDeletionPaths(asset *ports.WorkerDeletionAsset, physical bool) []string {
	paths := []string{}
	find := func(kind string, edited bool) {
		for _, file := range asset.Files {
			if file.Type == kind && file.Edited == edited {
				if file.Path != "" {
					paths = append(paths, file.Path)
				}
				return
			}
		}
	}
	find("thumbnail", false)
	find("preview", false)
	find("fullsize", false)
	find("fullsize", true)
	find("preview", true)
	find("thumbnail", true)
	find("encoded_video", false)
	if physical && !asset.Backup {
		find("sidecar", false)
		if asset.OriginalPath != "" {
			paths = append(paths, asset.OriginalPath)
		}
		if asset.LibraryID == nil && asset.RetainedOriginalPath != "" {
			paths = append(paths, asset.RetainedOriginalPath)
		}
	}
	return paths
}

// HandleWorkerJob 只接受原 backgroundTask/AssetDelete；缺失资产返回 failed，其他阶段错误原样传播。
// 原 undefined deleteOnDisk 在动图后续任务中仍省略；离线资产或 backup 记录不误删共用原片。
func (s *WorkerAssetDeletion) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "AssetDelete" {
		return "", errors.New("unsupported worker asset deletion job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var payload struct {
		ID           string `json:"id"`
		DeleteOnDisk *bool  `json:"deleteOnDisk"`
	}
	if err := json.Unmarshal(job.Data, &payload); err != nil {
		return "", err
	}
	asset, err := s.store.WorkerAssetForDeletion(ctx, payload.ID)
	if err != nil {
		return "", err
	}
	if asset == nil {
		return domain.WorkerJobFailed, nil
	}
	physical := payload.DeleteOnDisk != nil && *payload.DeleteOnDisk && !asset.Offline
	var motionFlag *bool
	if payload.DeleteOnDisk != nil {
		flag := *payload.DeleteOnDisk && !asset.Offline
		motionFlag = &flag
	}
	if asset.Stack != nil {
		remaining := []string{}
		for _, id := range asset.Stack.Members {
			if id != payload.ID {
				remaining = append(remaining, id)
			}
		}
		count := len(remaining)
		if asset.Stack.PrimaryID != payload.ID {
			count++
		}
		if count < 2 {
			if err := s.store.DeleteWorkerStack(ctx, asset.Stack.ID); err != nil {
				return "", err
			}
		} else if asset.Stack.PrimaryID == payload.ID {
			if err := s.store.PromoteWorkerStack(ctx, asset.Stack.ID, remaining[0]); err != nil {
				return "", err
			}
		}
	}
	if err := s.store.RemoveWorkerAsset(ctx, payload.ID); err != nil {
		return "", err
	}
	if asset.RetainedOriginalPath != "" {
		if guard, ok := s.store.(interface {
			WorkerRetainedOriginalInUse(context.Context, string) (bool, error)
		}); ok {
			used, err := guard.WorkerRetainedOriginalInUse(ctx, asset.RetainedOriginalPath)
			if err != nil {
				return "", err
			}
			if used {
				asset.RetainedOriginalPath = ""
			}
		} else {
			asset.RetainedOriginalPath = ""
		}
	}
	if asset.LibraryID == nil {
		if err := s.store.DecrementWorkerAssetUsage(ctx, asset.OwnerID, asset.Size, s.clock().Truncate(time.Millisecond)); err != nil {
			return "", err
		}
	}
	// 原 AssetDelete 两个监听器按服务顺序执行：先通知，再清理 original 移动历史。
	if err := s.notifications.NotifyWorkerAssetDeleted(ctx, asset.OwnerID, payload.ID); err != nil {
		return "", err
	}
	if err := s.store.ClearWorkerOriginalMoves(ctx, payload.ID); err != nil {
		return "", err
	}
	if asset.MotionID != nil {
		count, err := s.store.WorkerMotionReferences(ctx, *asset.MotionID)
		if err != nil {
			return "", err
		}
		if count == 0 {
			if err := s.jobs.QueueWorkerMotionDelete(ctx, *asset.MotionID, motionFlag); err != nil {
				return "", err
			}
		}
	}
	if err := s.jobs.DeleteAssetFiles(ctx, workerDeletionPaths(asset, physical)); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
