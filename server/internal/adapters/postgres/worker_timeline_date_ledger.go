package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerTimelineStore 借用原IdentityStore和完整任务SQL，为独立服务保留Node pg的裸message错误边界。
type WorkerTimelineStore struct{ *IdentityStore }

// NewWorkerTimelineStore 不建立新表或连接，返回仅当前队列角色使用的持久化适配。
func NewWorkerTimelineStore(pool *pgxpool.Pool) *WorkerTimelineStore {
	return &WorkerTimelineStore{NewIdentityStore(pool)}
}

// StartWorkerTask 保留原try外开始账本，数据库失败不被归类为图片处理错误。
func (s *WorkerTimelineStore) StartWorkerTask(ctx context.Context, task domain.WorkerTaskRef) error {
	return workerStoreFailure(s.IdentityStore.StartWorkerTask(ctx, task))
}

// FinishWorkerTask 仍使用原共享账本SQL；失败返回给run的原处理错误分类。
func (s *WorkerTimelineStore) FinishWorkerTask(ctx context.Context, task domain.WorkerTaskRef, outcome domain.WorkerJobOutcome) error {
	return workerStoreFailure(s.IdentityStore.FinishWorkerTask(ctx, task, outcome))
}

// FailWorkerTask 原failed/retrying账本错误覆盖处理错误，不隐藏数据库拒绝或强制取消。
func (s *WorkerTimelineStore) FailWorkerTask(ctx context.Context, task domain.WorkerTaskRef, cause error, retrying bool) error {
	return workerStoreFailure(s.IdentityStore.FailWorkerTask(ctx, task, cause, retrying))
}
