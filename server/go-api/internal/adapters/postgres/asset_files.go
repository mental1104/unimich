package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// assetFileRecord 将生成行转换为独立领域值，保留真实创建与更新时间，不泄漏 updateId。
func assetFileRecord(row sqlcgen.AssetFile) domain.AssetFileRecord {
	return domain.AssetFileRecord{ID: row.ID, AssetID: row.AssetId, Type: row.Type, Path: row.Path, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, IsEdited: row.IsEdited, IsProgressive: row.IsProgressive, IsTransparent: row.IsTransparent}
}

// SearchAssetFiles 在 ctx 下查询 query 并逐行转换，保留 SQL 返回顺序及非 nil 空集。
func (s *MediaStore) SearchAssetFiles(ctx context.Context, query domain.AssetFileQuery) ([]domain.AssetFileRecord, error) {
	rows, e := s.q.SearchAssetFiles(ctx, sqlcgen.SearchAssetFilesParams{AssetID: query.AssetID, FileType: query.Type, IsEdited: query.IsEdited, IsProgressive: query.IsProgressive, IsTransparent: query.IsTransparent})
	if e != nil {
		return nil, e
	}
	out := make([]domain.AssetFileRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, assetFileRecord(row))
	}
	return out, nil
}

// AssetFileByID 在 ctx 下读取 id；使用已有 databaseError 转换无行结果。
func (s *MediaStore) AssetFileByID(ctx context.Context, id string) (domain.AssetFileRecord, error) {
	row, e := s.q.AssetFileByID(ctx, id)
	return assetFileRecord(row), databaseError(e)
}

// OwnsAssetFile 在 ctx 下按 userID/id/elevated 检查原所有权，失败时不扩大可见范围。
func (s *MediaStore) OwnsAssetFile(ctx context.Context, userID, id string, elevated bool) (bool, error) {
	return s.q.OwnsAssetFile(ctx, sqlcgen.OwnsAssetFileParams{FileID: id, UserID: userID, Elevated: elevated})
}

// DeleteAssetFile 在 ctx 下只删除已授权 id 的元数据，物理清理由上层后续投递原 worker。
func (s *MediaStore) DeleteAssetFile(ctx context.Context, id string) error {
	return s.q.DeleteAssetFileRecord(ctx, id)
}
