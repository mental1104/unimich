package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

const (
	suggestionPageSize  = 5000
	suggestionAlbumDays = 10000
)

// 输入候选与待整理页面使用相同的账号、可见性、星级、普通相簿和智能规则排除条件。
const suggestionSelect = `SELECT asset.id::text, asset."originalPath", asset."originalFileName",
 asset.type, asset."fileCreatedAt", asset_exif.make, asset_exif.model, asset_exif.city,
 CASE WHEN asset_exif.latitude BETWEEN -90 AND 90 THEN asset_exif.latitude END,
 CASE WHEN asset_exif.longitude BETWEEN -180 AND 180 THEN asset_exif.longitude END
 FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`

// 只有本人私有的普通相簿可用作参考。不返回共享副本、成员照片、分享链接相簿或已删除资产。
// 坐标成对取平均值，缺失定位的成员仍可提供拍摄时间。
const suggestionAlbumDaysSQL = `SELECT a.id::text, a."albumName", min(p."fileCreatedAt"), max(p."fileCreatedAt"),
 avg(x.latitude), avg(x.longitude)
 FROM album a
 JOIN album_user u ON u."albumId"=a.id AND u."userId"=$1 AND u.role='owner'
 JOIN album_asset aa ON aa."albumId"=a.id
 JOIN asset p ON p.id=aa."assetId" AND p."ownerId"=$1 AND p."deletedAt" IS NULL
   AND p.visibility='timeline' AND p.type IN ('IMAGE','VIDEO')
 LEFT JOIN asset_exif x ON x."assetId"=p.id AND x.latitude BETWEEN -90 AND 90 AND x.longitude BETWEEN -180 AND 180
 WHERE a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT FROM album_user other WHERE other."albumId"=a.id AND other."userId"<>$1)
 AND NOT EXISTS(SELECT FROM shared_link l WHERE l."albumId"=a.id)
 AND NOT EXISTS(SELECT FROM user_metadata m WHERE m."userId"=$1 AND m.key LIKE $2 AND m.value->>'albumId'=a.id::text)
 GROUP BY a.id, a."albumName", (p."fileCreatedAt" AT TIME ZONE 'UTC')::date
 ORDER BY max(p."fileCreatedAt") DESC, a.id DESC LIMIT $3`

func (s *MediaStore) pendingSuggestions(ctx context.Context, user string, q domain.CollectionSearch) (domain.SearchPage, error) {
	if q.AlbumIDs != nil || q.Oldest || q.ShuffleSeed != nil {
		return domain.SearchPage{}, &domain.Fault{Kind: domain.Invalid, Message: "Suggestions require pending assets"}
	}
	b, err := collectionConditions(user, q)
	if err != nil {
		return domain.SearchPage{}, err
	}
	sql := collectionFrom(suggestionSelect, &b, true) + " ORDER BY " + collectionOrder(&b, q) + " LIMIT " + b.bind(suggestionPageSize+1)
	page := domain.SearchPage{AlbumDays: []domain.PendingAlbumDay{}}
	// 首页候选和相簿参考使用同一只读快照，游标续页不重算相簿聚合或从头扫描。
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL jit=off"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, sql, b.args...)
		if err != nil {
			return err
		}
		page.Suggestions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[domain.PendingSuggestion])
		if err != nil {
			return err
		}
		if len(page.Suggestions) > suggestionPageSize {
			page.HasNext = true
			page.Suggestions = page.Suggestions[:suggestionPageSize]
		}
		if q.Page != 1 || len(page.Suggestions) == 0 {
			return nil
		}
		rows, err = tx.Query(ctx, suggestionAlbumDaysSQL, user, sharePrefix+"%", suggestionAlbumDays+1)
		if err != nil {
			return err
		}
		page.AlbumDays, err = pgx.CollectRows(rows, pgx.RowToStructByPos[domain.PendingAlbumDay])
		if len(page.AlbumDays) > suggestionAlbumDays {
			page.AlbumsTruncated = true
			page.AlbumDays = page.AlbumDays[:suggestionAlbumDays]
		}
		return err
	})
	return page, err
}
