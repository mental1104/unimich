package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"slices"
)

// 使用同步层的 UUIDv7 变更索引和删除审计。旧时间从缓存取，删除和日期移动也会重算原日期。
const graphChanges = `WITH changed AS (
 SELECT id FROM asset WHERE "ownerId"=$1 AND "updateId">=$2
 UNION SELECT "assetId" FROM asset_audit WHERE "ownerId"=$1 AND id>=$2
 UNION SELECT "assetId" FROM asset_face WHERE "ownerId"=$1 AND "updateId">=$2
 UNION SELECT "assetId" FROM asset_face_audit WHERE id>=$2
 UNION SELECT "assetId" FROM album_asset WHERE "updateId">=$2
 UNION SELECT "assetId" FROM album_asset_audit WHERE id>=$2
 UNION SELECT "assetId" FROM asset_face WHERE "ownerId"=$1 AND "personGroupId" IN (
 SELECT "personGroupId" FROM person WHERE "ownerId"=$1 AND "updateId">=$2
 UNION SELECT "personGroupId" FROM person_audit WHERE "ownerId"=$1 AND id>=$2
 UNION SELECT unnest($3::uuid[]))
 UNION SELECT "assetId" FROM album_asset WHERE "albumId" IN (
 SELECT "albumId" FROM album_user WHERE "userId"=$1 AND "updateId">=$2
 UNION SELECT "albumId" FROM album_user_audit WHERE "userId"=$1 AND id>=$2
 UNION SELECT id FROM album WHERE "updateId">=$2)
) SELECT id::text FROM changed WHERE id IS NOT NULL`

func (s *MediaStore) graphDelta(ctx context.Context, owner string, old *graphSnapshot) (map[string]graphPhoto, string, []string, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, "", nil, err
	}
	defer tx.Rollback(ctx)
	// 不越过仍未提交的写事务，同毫秒 UUID 的乱序由一秒重叠吸收。
	var cursor string
	var ignored []string
	err = tx.QueryRow(ctx, `SELECT immich_uuid_v7(least(transaction_timestamp(),(SELECT min(xact_start) FROM pg_stat_activity WHERE datname=current_database() AND backend_type='client backend'))-interval '1 second')::text,
 ARRAY(SELECT k.key FROM user_metadata m CROSS JOIN LATERAL jsonb_each_text(m.value) k WHERE m."userId"=$1 AND m.key='fork-browse:people-ignored' AND k.value='true' ORDER BY 1)`, owner).Scan(&cursor, &ignored)
	if err != nil {
		return nil, "", nil, err
	}
	changes := make(map[string]graphPhoto)
	var ids []string
	if old.Cursor != "" {
		var groups []string
		if !slices.Equal(old.Ignored, ignored) {
			groups = append(slices.Clone(old.Ignored), ignored...)
		}
		rows, err := tx.Query(ctx, graphChanges, owner, old.Cursor, groups)
		if err != nil {
			return nil, "", nil, err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, "", nil, err
		}
		if len(ids) == 0 {
			return changes, cursor, ignored, nil
		}
		for _, id := range ids {
			changes[id] = graphPhoto{}
		}
	}
	rows, err := tx.Query(ctx, graphPhotos, owner, ids)
	if err != nil {
		return nil, "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p graphPhoto
		if err := rows.Scan(&p.ID, &p.At, &p.People, &p.Albums); err != nil {
			return nil, "", nil, err
		}
		changes[p.ID] = p
	}
	return changes, cursor, ignored, rows.Err()
}
