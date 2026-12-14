package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

// sampleSearchItems 在 ctx 下按 b/order/size 执行固定内部排序，再加载 viewer 实际请求的关联；order 不接受 HTTP 文本。
func (s *MediaStore) sampleSearchItems(ctx context.Context, viewer string, b searchSQL, order string, size int64, options searchResultOptions) ([]domain.AssetDetail, error) {
	rows, e := s.pool.Query(ctx, `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+strings.Join(b.conditions, " AND ")+" ORDER BY "+order+" LIMIT "+b.bind(size), b.args...)
	if e != nil {
		return nil, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	return s.searchItems(ctx, viewer, ids, options)
}

// discoverySearchCondition 在旧客户端省略筛选时沿用推荐评级，未评级/缺少 EXIF 同样合格，不限定资产类型。
const discoverySearchCondition = `NOT EXISTS(SELECT 1 FROM asset_exif discovery_exif WHERE discovery_exif."assetId"=asset.id AND discovery_exif.rating IS NOT NULL AND discovery_exif.rating NOT IN(3,4,5))`

func (b *searchSQL) filterRandomRatings(ratings []int32) {
	if len(ratings) == 0 {
		b.conditions = append(b.conditions, discoverySearchCondition)
		return
	}
	b.filterRatings(ratings)
}

// 固定种子和 UUID 形成全序。直接由上页末项重算边界，即使该项已删除也不用回查或移动偏移量。
func (b *searchSQL) shuffleOrder(cursor *domain.ShuffleCursor) string {
	if cursor == nil {
		return "random()"
	}
	seed := b.bind(int64(cursor.Seed)) + "::bigint"
	rank := "hashtextextended(asset.id::text," + seed + ")"
	if cursor.After != "" {
		id := b.bind(cursor.After) + "::uuid"
		b.conditions = append(b.conditions, "("+rank+",asset.id)>(hashtextextended("+id+"::text,"+seed+"),"+id+")")
	}
	return rank + ",asset.id"
}

func (s *MediaStore) SearchLegacyRandom(ctx context.Context, viewer string, elevated bool, q domain.MetadataSearch) ([]domain.AssetDetail, error) {
	if q.Shuffle != nil && q.Exclusions != nil && (q.WithStacked == nil || !*q.WithStacked) {
		return s.randomExclusionPage(ctx, viewer, elevated, q)
	}
	b, e := legacySearchConditions(viewer, elevated, q, true)
	if e != nil {
		return nil, e
	}
	if err := b.excludeAlbums(viewer, q.Exclusions); err != nil {
		return nil, err
	}
	b.filterRandomRatings(q.Ratings)
	order := b.shuffleOrder(q.Shuffle)
	return s.sampleSearchItems(ctx, viewer, b, order, q.Size, searchResultOptions{EXIF: q.WithEXIF, People: q.WithPeople})
}

// SearchStructuredRandom 在 ctx 下保留 q 的 OR 相册范围和结构化删除语义，再按推荐评级抽样。
func (s *MediaStore) SearchStructuredRandom(ctx context.Context, viewer string, q domain.StructuredSearch) ([]domain.AssetDetail, error) {
	b, e := structuredSearchConditions(viewer, q)
	if e != nil {
		return nil, e
	}
	b.filterRandomRatings(q.Ratings)
	return s.sampleSearchItems(ctx, viewer, b, "random()", q.Size, searchResultOptions{EXIF: q.WithEXIF, People: q.WithPeople})
}

// SearchLarge 在 ctx 下始终关联实际 EXIF，按严格大于 minFileSize 和大小降序取 q.Size 项；隐藏资产需显式指定。
func (s *MediaStore) SearchLarge(ctx context.Context, viewer string, elevated bool, q domain.MetadataSearch, minFileSize int64) ([]domain.AssetDetail, error) {
	q.WithEXIF = true
	b, e := legacySearchConditions(viewer, elevated, q, true)
	if e != nil {
		return nil, e
	}
	if q.Visibility != "hidden" {
		b.conditions = append(b.conditions, "asset.visibility!='hidden'")
	}
	b.conditions = append(b.conditions, `asset_exif."fileSizeInByte">`+b.bind(minFileSize))
	return s.sampleSearchItems(ctx, viewer, b, `asset_exif."fileSizeInByte" DESC`, q.Size, searchResultOptions{EXIF: true})
}
