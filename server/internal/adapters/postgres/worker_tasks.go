package postgres

import (
	"context"
	"errors"
	"time"
	"unicode/utf16"

	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.WorkerTaskLedger = (*IdentityStore)(nil)

// StartWorkerTask 在 ctx 下开始一次真实尝试，保留既有代次和排队时间，累加 attempts。
func (s *IdentityStore) StartWorkerTask(ctx context.Context, task domain.WorkerTaskRef) error {
	return s.queries.StartWorkerAssetTask(ctx, sqlcgen.StartWorkerAssetTaskParams{AssetID: task.AssetID, TaskName: task.Stage, StartedAt: time.Now()})
}

// FinishWorkerTask 只接受原 success/skipped，清除失败信息并记录完成时间；不存在的记录保持无副作用。
func (s *IdentityStore) FinishWorkerTask(ctx context.Context, task domain.WorkerTaskRef, outcome domain.WorkerJobOutcome) error {
	status := ""
	switch outcome {
	case domain.WorkerJobSuccess:
		status = "completed"
	case domain.WorkerJobNoStreams:
		if task.Stage != "thumbnail-generation" {
			return errors.New("invalid no-stream task")
		}
		_, err := s.pool.Exec(ctx, `UPDATE fork_asset_task_status SET status='skipped',"completedAt"=now(),"updatedAt"=now(),"failedAt"=NULL,"errorMessage"='no-media-streams' WHERE "assetId"=$1 AND "taskName"='thumbnail-generation' AND status='running'`, task.AssetID)
		return err
	case domain.WorkerJobSkipped:
		status = "skipped"
	default:
		return errors.New("invalid worker completion outcome")
	}
	return s.queries.FinishWorkerAssetTask(ctx, sqlcgen.FinishWorkerAssetTaskParams{AssetID: task.AssetID, TaskName: task.Stage, Status: status, FinishedAt: time.Now()})
}

// workerTaskErrorText 按原 JS slice(0,4000) 的 UTF-16 单元截断；落在代理对中间时转换为 UTF-8 替代字符。
// cause 为本次真实执行错误，不附加任务负载、文件路径或其他上下文。
func workerTaskErrorText(cause error) string {
	units := utf16.Encode([]rune(cause.Error()))
	if len(units) > 4000 {
		units = units[:4000]
	}
	return string(utf16.Decode(units))
}

// FailWorkerTask 保留原 queued/failed 迁移，metadata 失败始终为 failed；错误向执行器返回而非吞掉。
// ctx 取消时停止查询；不重试整条业务流程，不覆盖 generation、attempts 或既有完成时间。
func (s *IdentityStore) FailWorkerTask(ctx context.Context, task domain.WorkerTaskRef, cause error, retrying bool) error {
	if task.Stage == "metadata-extraction" {
		retrying = false
	}
	return s.queries.FailWorkerAssetTask(ctx, sqlcgen.FailWorkerAssetTaskParams{AssetID: task.AssetID, TaskName: task.Stage, Retrying: retrying, ErrorMessage: workerTaskErrorText(cause), FailedAt: time.Now()})
}
