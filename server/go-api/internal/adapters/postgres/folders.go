package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"strings"
)

// OriginalFolderPaths 在 ctx 下读取 userID 的真实父目录；只移除一个尾斜杠，保留源正则行为。
func (s *MediaStore) OriginalFolderPaths(ctx context.Context, userID string) ([]string, error) {
	rows, e := s.q.OriginalFolderPaths(ctx, userID)
	if e != nil {
		return nil, e
	}
	result := make([]string, 0, len(rows))
	for _, row := range rows {
		result = append(result, strings.TrimSuffix(row, "/"))
	}
	return result, nil
}

// OriginalFolderAssets 在 ctx 下读取 userID/prefix 对应直接子资源及可空 EXIF；原片路径只作为数据返回。
func (s *MediaStore) OriginalFolderAssets(ctx context.Context, userID, prefix string) ([]domain.AssetDetail, error) {
	rows, e := s.q.OriginalFolderAssets(ctx, sqlcgen.OriginalFolderAssetsParams{UserID: userID, Prefix: prefix})
	if e != nil {
		return nil, e
	}
	result := make([]domain.AssetDetail, 0, len(rows))
	for _, row := range rows {
		asset := assetReadModel(row)
		exif, e := s.q.AssetEXIF(ctx, row.ID)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return nil, e
		}
		if e == nil {
			asset.EXIF = assetEXIFModel(exif)
		}
		result = append(result, asset)
	}
	return result, nil
}
