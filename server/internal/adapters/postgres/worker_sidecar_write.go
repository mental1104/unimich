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

// UnlockWorkerSidecarProperties 在 ctx 下独立提交 id 的 properties 解锁，保留未指定字段，不回滚已落盘侧车。
func (s *IdentityStore) UnlockWorkerSidecarProperties(ctx context.Context, id string, properties []string) error {
	return workerStoreFailure(s.queries.UnlockWorkerSidecarProperties(ctx, sqlcgen.UnlockWorkerSidecarPropertiesParams{AssetID: id, Properties: properties}))
}
