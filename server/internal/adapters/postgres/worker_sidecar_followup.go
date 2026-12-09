package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"time"
)

// WorkerSidecarAssetType 在 ctx 下读取 id 的原类型，不排除隐藏或回收站；缺失返回 nil。
func (s *IdentityStore) WorkerSidecarAssetType(ctx context.Context, id string) (*string, error) {
	value, err := s.queries.WorkerSidecarAssetType(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return &value, nil
}

// QueueWorkerSidecarMetadata 在 ctx 下按原强制分支提交 id/now；原 FK/触发器失败直接传播，不先生产 Redis 作业。
func (s *IdentityStore) QueueWorkerSidecarMetadata(ctx context.Context, id string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerSidecarMetadata(ctx, sqlcgen.QueueWorkerSidecarMetadataParams{AssetID: id, Now: now}))
}

// FailWorkerSidecarMetadata 复用原 metadata 失败账本和 UTF-16 消息截断；ctx 失败不伪装失败记录已写入。
func (s *IdentityStore) FailWorkerSidecarMetadata(ctx context.Context, id string, cause error) error {
	return s.FailWorkerTask(ctx, domain.WorkerTaskRef{AssetID: id, Stage: "metadata-extraction"}, cause, false)
}
