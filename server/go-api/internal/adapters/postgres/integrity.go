package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// integrityModel 将 row 的原字段转成领域记录，不填造空引用或时间。
func integrityModel(row sqlcgen.IntegrityReport) domain.IntegrityItem {
	return domain.IntegrityItem{ID: row.ID, Type: row.Type, Path: row.Path, CreatedAt: row.CreatedAt, AssetID: row.AssetId, FileAssetID: row.FileAssetId}
}

// IntegritySummary 在 ctx 下读取三类真实计数，未知数据库类型不扩展响应字段。
func (s *MediaStore) IntegritySummary(ctx context.Context) (map[string]int64, error) {
	rows, e := s.q.IntegritySummary(ctx)
	if e != nil {
		return nil, e
	}
	out := map[string]int64{"untracked_file": 0, "missing_file": 0, "checksum_mismatch": 0}
	for _, row := range rows {
		if _, ok := out[row.Type]; ok {
			out[row.Type] = row.Count
		}
	}
	return out, nil
}

// IntegrityPage 在 ctx 下使用 query 的包含式游标，额外一行只生成下一页游标，不重复放进本页。
func (s *MediaStore) IntegrityPage(ctx context.Context, query domain.IntegrityQuery) (domain.IntegrityPage, error) {
	rows, e := s.q.IntegrityPage(ctx, sqlcgen.IntegrityPageParams{ReportType: query.Type, Cursor: query.Cursor, RowLimit: query.Limit + 1})
	if e != nil {
		return domain.IntegrityPage{}, e
	}
	out := domain.IntegrityPage{Items: []domain.IntegrityItem{}}
	for i, row := range rows {
		if int64(i) == query.Limit {
			id := row.ID
			out.NextCursor = &id
			break
		}
		out.Items = append(out.Items, integrityModel(row))
	}
	return out, nil
}

// IntegrityByID 在 ctx 下读取 id 的精确记录，沿用通用无行错误，不扩大查询范围。
func (s *MediaStore) IntegrityByID(ctx context.Context, id string) (domain.IntegrityItem, error) {
	row, e := s.q.IntegrityByID(ctx, id)
	return integrityModel(row), databaseError(e)
}

// IntegrityCSV 按原 createdAt DESC 顺序流式加载 reportType，yield 失败立即关闭游标并返回，不缓存整表。
func (s *MediaStore) IntegrityCSV(ctx context.Context, reportType string, yield func(domain.IntegrityItem) error) error {
	rows, e := s.pool.Query(ctx, `SELECT id,type,"assetId","fileAssetId",path FROM integrity_report WHERE type=$1 ORDER BY "createdAt" DESC`, reportType)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var item domain.IntegrityItem
		if e = rows.Scan(&item.ID, &item.Type, &item.AssetID, &item.FileAssetID, &item.Path); e != nil {
			return e
		}
		if e = yield(item); e != nil {
			return e
		}
	}
	return rows.Err()
}

// DeleteIntegrityReport 在 ctx 下删除 id 的报告，不物理删除文件或资产。
func (s *MediaStore) DeleteIntegrityReport(ctx context.Context, id string) error {
	return s.q.DeleteIntegrityReport(ctx, id)
}

// TrashIntegrityAsset 在 ctx 下更新报告精确关联 id 的回收站状态；原数据库触发器负责更新时间与同步账本。
func (s *MediaStore) TrashIntegrityAsset(ctx context.Context, id string) error {
	return s.q.TrashIntegrityAsset(ctx, id)
}

// IntegrityPathTracked 在 ctx 下重查 path 的三种真实引用，避免旧报告删除后来登记的文件。
func (s *MediaStore) IntegrityPathTracked(ctx context.Context, path string) (bool, error) {
	return s.q.IntegrityPathTracked(ctx, path)
}
