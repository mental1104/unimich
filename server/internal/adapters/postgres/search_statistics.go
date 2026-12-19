package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

// searchCount 在 ctx 下执行 b 的固定筛选和绑定参数，返回数据库全量计数，不经过分页列表。
func (s *MediaStore) searchCount(ctx context.Context, b searchSQL) (int64, error) {
	var total int64
	e := s.pool.QueryRow(ctx, `SELECT count(*) FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+strings.Join(b.conditions, " AND "), b.args...).Scan(&total)
	return total, e
}

// SearchLegacyCount 在 ctx 下按本人/伙伴和旧条件计数，沿用旧默认删除过滤和 EXIF 关联。
func (s *MediaStore) SearchLegacyCount(ctx context.Context, userID string, elevated bool, q domain.MetadataSearch) (int64, error) {
	b, e := s.albumMediaConditions(ctx, userID, elevated, domain.AlbumMediaFilter{Legacy: &q})
	if e != nil {
		return 0, e
	}
	return s.albumSearchCount(ctx, userID, b, q.CacheAlbumCount)
}

// SearchStructuredCount 在 ctx 下按已授权的新筛选树计数，保留 OR 相册分支各自的资源边界。
func (s *MediaStore) SearchStructuredCount(ctx context.Context, userID string, q domain.StructuredSearch) (int64, error) {
	b, e := s.albumMediaConditions(ctx, userID, false, domain.AlbumMediaFilter{Structured: &q})
	if e != nil {
		return 0, e
	}
	return s.albumSearchCount(ctx, userID, b, q.CacheAlbumCount)
}
