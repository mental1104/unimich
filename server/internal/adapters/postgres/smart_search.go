package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

// SmartSearchEmbedding 在 ctx 下返回 assetID 原向量文本，缺失返回 nil；调用者必须先核对 asset.read 资源权限。
func (s *MediaStore) SmartSearchEmbedding(ctx context.Context, assetID string) (*string, error) {
	value, e := s.q.SmartSearchEmbedding(ctx, assetID)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &value, nil
}

// SmartSearchLegacy 保留 userID/elevated/query 的旧筛选及 stack 关联；embedding 只作为绑定向量值，不进入 SQL 文本。
func (s *MediaStore) SmartSearchLegacy(ctx context.Context, userID string, elevated bool, query domain.MetadataSearch, embedding string) (domain.SearchPage, error) {
	b, e := legacySearchConditions(userID, elevated, query, true)
	if e != nil {
		return domain.SearchPage{}, e
	}
	return s.rankedSearch(ctx, userID, b, embedding, query.Size, (query.Page-1)*query.Size, searchResultOptions{EXIF: query.WithEXIF, Stack: true})
}

// SmartSearchStructured 保留已授权 query 的所有分支范围，智能相簿浏览额外返回叠放关系。
func (s *MediaStore) SmartSearchStructured(ctx context.Context, userID string, query domain.StructuredSearch, embedding string) (domain.SearchPage, error) {
	b, e := s.portraitConditions(ctx, userID, query)
	if e != nil {
		return domain.SearchPage{}, e
	}
	return s.rankedSearch(ctx, userID, b, embedding, query.Size, query.Offset, searchResultOptions{EXIF: query.WithEXIF, Stack: query.Browse.Order != ""})
}

// rankedSearch 在原只读查询事务设置 CLIP probes=1，再按数据库距离及 ID 稳定排名；多取一项判断下一页。
// b 必须来自固定条件构造器；size/offset 为上层已验证分页。实体装配沿用既有搜索读取器，批量一致性/性能仍需后续验收。
func (s *MediaStore) rankedSearch(ctx context.Context, userID string, b searchSQL, embedding string, size, offset int64, options searchResultOptions) (domain.SearchPage, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.SearchPage{}, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "SET LOCAL vchordrq.probes = 1"); e != nil {
		return domain.SearchPage{}, e
	}
	statement := `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id JOIN smart_search ON smart_search."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + ` ORDER BY smart_search.embedding <=> ` + b.bind(embedding) + `::vector,asset.id ASC LIMIT ` + b.bind(size+1) + ` OFFSET ` + b.bind(offset)
	rows, e := tx.Query(ctx, statement, b.args...)
	if e != nil {
		return domain.SearchPage{}, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return domain.SearchPage{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.SearchPage{}, e
	}
	result := domain.SearchPage{Offset: offset, HasNext: int64(len(ids)) > size}
	if result.HasNext {
		ids = ids[:size]
	}
	result.Items, e = s.searchItems(ctx, userID, ids, options)
	return result, e
}
