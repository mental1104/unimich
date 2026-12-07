package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Metadata 在 ctx 取消前读取 id 的全部或指定 key，不过滤调用者可读资产的内部键。
func (s *MediaStore) Metadata(ctx context.Context, id string, key *string) ([]domain.AssetMetadata, error) {
	args := sqlcgen.ReadAssetMetadataParams{ID: id, ByKey: key != nil}
	if key != nil {
		args.Key = *key
	}
	rows, e := s.q.ReadAssetMetadata(ctx, args)
	if e != nil {
		return nil, e
	}
	result := make([]domain.AssetMetadata, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.AssetMetadata{AssetID: id, Key: row.Key, Value: row.Value, UpdatedAt: row.UpdatedAt})
	}
	return result, nil
}

// UpsertMetadata 在 ctx 下原子写入 items；所有值为已验证 JSON 对象，不经浮点数重编码。
func (s *MediaStore) UpsertMetadata(ctx context.Context, items []domain.AssetMetadata) ([]domain.AssetMetadata, error) {
	payload, e := json.Marshal(items)
	if e != nil {
		return nil, e
	}
	rows, e := s.q.UpsertAssetMetadata(ctx, payload)
	if e != nil {
		return nil, e
	}
	result := make([]domain.AssetMetadata, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.AssetMetadata{AssetID: row.AssetId, Key: row.Key, Value: row.Value, UpdatedAt: row.UpdatedAt})
	}
	return result, nil
}

// DeleteMetadata 在 ctx 下逐键删除 items，保留原事务范围及每条语句的审计触发器边界。
func (s *MediaStore) DeleteMetadata(ctx context.Context, items []domain.AssetMetadata) error {
	if len(items) == 0 {
		return nil
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	for _, item := range items {
		if e = q.DeleteAssetMetadata(ctx, sqlcgen.DeleteAssetMetadataParams{ID: item.AssetID, Key: item.Key}); e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}

var _ ports.AssetMetadataStore = (*MediaStore)(nil)
