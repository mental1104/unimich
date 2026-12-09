package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerSidecarForWrite 在 ctx 下读取 id 的资产及 EXIF；缺少任一行返回 nil，不过滤隐藏/软删除。
func (s *IdentityStore) WorkerSidecarForWrite(ctx context.Context, id string) (*ports.WorkerSidecarWriteAsset, error) {
	raw, err := s.queries.WorkerSidecarForWrite(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var result ports.WorkerSidecarWriteAsset
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// WorkerSidecarLocks 在 ctx 下重新读取 id 的当前锁；行或锁不存在返回空集合，SQL 错误传播。
func (s *IdentityStore) WorkerSidecarLocks(ctx context.Context, id string) ([]string, error) {
	locks, err := s.queries.WorkerSidecarLocks(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, nil
	}
	return locks, workerStoreFailure(err)
}

// WorkerSidecarSource 在 ctx 下于落盘后读取 id 的原文件名；已被并发删除返回 nil，不阻止后续空更新。
func (s *IdentityStore) WorkerSidecarSource(ctx context.Context, id string) (*ports.WorkerSidecarSource, error) {
	row, err := s.queries.WorkerSidecarSource(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	return &ports.WorkerSidecarSource{OriginalPath: row.OriginalPath, OriginalFileName: row.OriginalFileName}, nil
}

// UnlockWorkerSidecarProperties 在 ctx 下独立提交 id 的 properties 解锁，保留未指定字段，不回滚已落盘侧车。
func (s *IdentityStore) UnlockWorkerSidecarProperties(ctx context.Context, id string, properties []string) error {
	return workerStoreFailure(s.queries.UnlockWorkerSidecarProperties(ctx, sqlcgen.UnlockWorkerSidecarPropertiesParams{AssetID: id, Properties: properties}))
}
