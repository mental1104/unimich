package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

func (s *MediaStore) randomExclusionPage(ctx context.Context, viewer string, elevated bool, q domain.MetadataSearch) ([]domain.AssetDetail, error) {
	statement, args, e := randomSampleSQL(viewer, elevated, q)
	if e != nil {
		return nil, e
	}
	rows, e := s.pool.Query(ctx, statement, args...)
	if e != nil {
		return nil, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	return s.searchItems(ctx, viewer, ids, searchResultOptions{EXIF: q.WithEXIF, People: q.WithPeople})
}

// 先排序基础候选，再逐项检查智能排除。LATERAL 的 OFFSET 0 保留按序取满一页即停的执行边界。
// 外层显式按同一个哈希和 UUID 排序，游标仍以整库固定种子的顺序继续。
func randomSampleSQL(viewer string, elevated bool, q domain.MetadataSearch) (string, []any, error) {
	b, e := legacySearchConditions(viewer, elevated, q, true)
	if e != nil {
		return "", nil, e
	}
	var rules domain.CollectionSearch
	exclusions := q.Exclusions
	if q.Shuffle != nil && exclusions != nil {
		rules.Legacy, rules.Structured = exclusions.Legacy, exclusions.Structured
		basic := *exclusions
		basic.Legacy, basic.Structured = nil, nil
		exclusions = &basic
	}
	if err := b.excludeAlbums(viewer, exclusions); err != nil {
		return "", nil, err
	}
	b.filterRandomRatings(q.Ratings)
	order := b.shuffleOrder(q.Shuffle)
	base := strings.Join(b.conditions, " AND ")
	b.conditions = nil
	if err := addCollectionRules(&b, rules); err != nil {
		return "", nil, err
	}
	from := ` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`
	statement := "SELECT asset.id::text" + from + " WHERE " + base + " ORDER BY " + order
	if len(b.conditions) > 0 {
		rank := strings.TrimSuffix(order, ",asset.id")
		statement = "SELECT candidates.id::text FROM (SELECT asset.id," + rank + " AS rank" + from +
			" WHERE " + base + " ORDER BY " + order + " OFFSET 0) candidates CROSS JOIN LATERAL (SELECT 1" + from +
			" WHERE asset.id=candidates.id AND " + strings.Join(b.conditions, " AND ") +
			" OFFSET 0) matched ORDER BY candidates.rank,candidates.id"
	}
	return statement + " LIMIT " + b.bind(q.Size), b.args, nil
}
