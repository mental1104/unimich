package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

var _ ports.WorkerAssetDeletionStore = (*IdentityStore)(nil)

// WorkerAssetForDeletion 在 ctx 下反序列化原删除快照，保留 NULL/空 backup 的区别和 JS Number 文件大小。
func (s *IdentityStore) WorkerAssetForDeletion(ctx context.Context, id string) (*ports.WorkerDeletionAsset, error) {
	raw, err := s.queries.WorkerAssetForDeletion(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var result ports.WorkerDeletionAsset
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteWorkerStack 在 ctx 下独立删除 id，保持原重复删除不报错，不在此处执行资产删除。
func (s *IdentityStore) DeleteWorkerStack(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerDeletionStack(ctx, id))
}

// PromoteWorkerStack 更新 id 的封面；零行更新返回原 Kysely NoResultError 文本。
func (s *IdentityStore) PromoteWorkerStack(ctx context.Context, id, primary string) error {
	n, err := s.queries.PromoteWorkerDeletionStack(ctx, sqlcgen.PromoteWorkerDeletionStackParams{StackID: id, PrimaryID: primary})
	if err != nil {
		return workerStoreFailure(err)
	}
	if n == 0 {
		return errors.New("no result")
	}
	return nil
}

// RemoveWorkerAsset 在 ctx 下删除精确 id，FK 和审计仍由当前数据库维护，不额外开事务。
func (s *IdentityStore) RemoveWorkerAsset(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.RemoveWorkerDeletionAsset(ctx, id))
}

// DecrementWorkerAssetUsage 将 size 按原 JS Number 取负并生成十进制文本，更新有效 owner 和 now。
// ctx 取消/数值编码/数据库错误返回调用方，不回滚先前资产删除。
func (s *IdentityStore) DecrementWorkerAssetUsage(ctx context.Context, owner string, size float64, now time.Time) error {
	delta, err := json.Marshal(-size)
	if err != nil {
		return err
	}
	return workerStoreFailure(s.queries.DecrementWorkerDeletionUsage(ctx, sqlcgen.DecrementWorkerDeletionUsageParams{Delta: string(delta), UpdatedAt: now, OwnerID: owner}))
}

// WorkerMotionReferences 在 ctx 下统计全部 motion 引用，不排除软删除或不同用户的引用。
func (s *IdentityStore) WorkerMotionReferences(ctx context.Context, motion string) (int64, error) {
	n, err := s.queries.WorkerDeletionMotionReferences(ctx, motion)
	return n, workerStoreFailure(err)
}

// ClearWorkerOriginalMoves 在 ctx 下执行原 AssetDelete 第二个监听器，只清理 original 历史。
func (s *IdentityStore) ClearWorkerOriginalMoves(ctx context.Context, asset string) error {
	return workerStoreFailure(s.queries.ClearWorkerDeletionOriginalMoves(ctx, asset))
}
