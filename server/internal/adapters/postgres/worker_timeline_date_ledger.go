package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerTimelineStore 借用原IdentityStore和完整任务SQL，为独立服务保留Node pg的裸message错误边界。
type WorkerTimelineStore struct {
	*IdentityStore
	ReadSnapshot func(context.Context, string, string, []byte) ([]byte, error)
}

// NewWorkerTimelineStore 不建立新表或连接，返回仅当前队列角色使用的持久化适配。
func NewWorkerTimelineStore(pool *pgxpool.Pool) *WorkerTimelineStore {
	return &WorkerTimelineStore{IdentityStore: NewIdentityStore(pool)}
}

// StartTimelineTask 原子判断是否仍需读取，避免在暂停前排队的任务覆盖人工确认。
func (s *WorkerTimelineStore) StartTimelineTask(ctx context.Context, id string) (bool, error) {
	n, err := s.queries.StartTimelineTask(ctx, id)
	return n > 0, workerStoreFailure(err)
}

// FinishWorkerTask 仍使用原共享账本SQL；失败返回给run的原处理错误分类。
func (s *WorkerTimelineStore) FinishWorkerTask(ctx context.Context, task domain.WorkerTaskRef, outcome domain.WorkerJobOutcome) error {
	if outcome == domain.TimelineExifUnsupported || outcome == domain.TimelineVideoMissing {
		n, err := s.queries.FinishTimelineDatabaseDate(ctx, task.AssetID)
		if err != nil || n > 0 {
			return workerStoreFailure(err)
		}
	}
	switch outcome {
	case domain.TimelineSharedDate, domain.TimelineVideoPresent, domain.TimelineVideoMissing, domain.TimelineExifPresent, domain.TimelineExifProtected, domain.TimelineExifUnsupported:
		_, err := s.pool.Exec(ctx, `UPDATE fork_asset_task_status SET status='skipped',"completedAt"=now(),"failedAt"=NULL,"updatedAt"=now(),"errorMessage"=$2 WHERE "taskName"='timeline-date-freeze' AND "assetId"=$1 AND status='running'`, task.AssetID, string(outcome))
		return workerStoreFailure(err)
	}
	return workerStoreFailure(s.IdentityStore.FinishWorkerTask(ctx, task, outcome))
}

// FailWorkerTask 原failed/retrying账本错误覆盖处理错误，不隐藏数据库拒绝或强制取消。
func (s *WorkerTimelineStore) FailWorkerTask(ctx context.Context, task domain.WorkerTaskRef, cause error, retrying bool) error {
	return workerStoreFailure(s.IdentityStore.FailWorkerTask(ctx, task, cause, retrying))
}

// NeedsIntakeDate 只拦截首次接入的在线图片。已完成元数据、已有日期终态或视频不重排。
// 日期警告仍保留在独立账本；未提交的 prepared 写入不能放行。
func (s *WorkerTimelineStore) NeedsIntakeDate(ctx context.Context, id string) (bool, error) {
	var need bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset a
 LEFT JOIN asset_job_status j ON j."assetId"=a.id
 LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='timeline-date-freeze'
 WHERE a.id=$1 AND a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline" AND j."metadataExtractedAt" IS NULL
 AND (t.status IS NULL OR t.status IN ('queued','running') OR EXISTS(
 SELECT 1 FROM asset_metadata m WHERE m."assetId"=a.id AND m.key='fork.timeline-date-freeze' AND m.value->>'phase'='prepared')))`, id).Scan(&need)
	return need, err
}

func (s *WorkerTimelineStore) FinishTimelineDisplayDate(ctx context.Context, id, reason string) (bool, error) {
	n, err := s.queries.FinishTimelineDisplayDate(ctx, sqlcgen.FinishTimelineDisplayDateParams{AssetID: id, Reason: reason})
	return n > 0, workerStoreFailure(err)
}
