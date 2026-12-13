package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

// 仅填充空白地名。保留本次实际写入的值，以便撤销或改用普通位置编辑时不误删随后修正的地名。
const confirmGeoFillSQL = `WITH saved AS (
 INSERT INTO asset_metadata ("assetId",key,value)
 SELECT e."assetId",'fork.geo-fill',jsonb_build_object(
   'batch',$2::text,'latitude',$3::float8,'longitude',$4::float8,'embedded',false,
   'city',CASE WHEN e.city IS NULL THEN $5::text END,
   'state',CASE WHEN e.state IS NULL THEN $6::text END,
   'country',CASE WHEN e.country IS NULL THEN $7::text END)
 FROM asset_exif e WHERE e."assetId"=ANY($1::uuid[]) AND isfinite(e."dateTimeOriginal") AND ` + geoFillMissing + `
 ON CONFLICT ("assetId",key) DO NOTHING RETURNING "assetId",value
)
UPDATE asset_exif e SET latitude=$3,longitude=$4,
 city=coalesce(e.city,m.value->>'city'),state=coalesce(e.state,m.value->>'state'),country=coalesce(e.country,m.value->>'country'),
 "lockedProperties"=array_append(e."lockedProperties",'fork.geo-fill'::varchar)
FROM saved m WHERE e."assetId"=m."assetId"`

const clearGeoFillFields = `
 city=nullif(e.city,m.value->>'city'),state=nullif(e.state,m.value->>'state'),country=nullif(e.country,m.value->>'country'),
 "lockedProperties"=nullif(array_remove(e."lockedProperties",'fork.geo-fill'::varchar),'{}'::varchar[])`

const undoGeoFillSQL = `WITH removed AS (
 DELETE FROM asset_metadata m USING asset_exif e
 WHERE m."assetId"=e."assetId" AND e."assetId"=ANY($1::uuid[]) AND m.key='fork.geo-fill'
 AND m.value->>'batch'=$2 AND m.value->'embedded'='false'::jsonb AND ` + geoFillMatched + `
 RETURNING m."assetId",m.value
)
UPDATE asset_exif e SET latitude=NULL,longitude=NULL,` + clearGeoFillFields + `
FROM removed m WHERE e."assetId"=m."assetId"`

// ConfirmGeoFill 仅写图库，不锁普通经纬度字段，避免其他编辑触发的旁车任务意外嵌入位置。
func (s *MediaStore) ConfirmGeoFill(ctx context.Context, owner, batch string, ids []string, latitude, longitude float64, location domain.GeodataLocation) error {
	if !(latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180) || latitude == 0 && longitude == 0 {
		return &domain.Fault{Kind: domain.Invalid, Message: "Invalid coordinates"}
	}
	return s.changeGeoFill(ctx, owner, batch, ids, confirmGeoFillSQL, latitude, longitude, location.City, location.State, location.Country)
}

// UndoGeoFill 只能撤销本人当前批次、位置未变且没有写入原片的项。
func (s *MediaStore) UndoGeoFill(ctx context.Context, owner, batch string, ids []string) error {
	return s.changeGeoFill(ctx, owner, batch, ids, undoGeoFillSQL)
}

func (s *MediaStore) changeGeoFill(ctx context.Context, owner, batch string, ids []string, statement string, fields ...any) error {
	if len(ids) == 0 || len(ids) > 200 || batch == "" {
		return &domain.Fault{Kind: domain.Invalid, Message: "Invalid location batch"}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// 与写回原片保持同一锁序。重复 ID、撤权、已修改或已写回都使整组回滚。
		steps := []struct {
			sql  string
			args []any
		}{
			{`SELECT a.id FROM asset a WHERE ` + geoFillOwner + ` AND a.id=ANY($2::uuid[]) ORDER BY a.id FOR UPDATE`, []any{owner, ids}},
			{`SELECT "assetId" FROM asset_exif WHERE "assetId"=ANY($1::uuid[]) ORDER BY "assetId" FOR UPDATE`, []any{ids}},
			{statement, append([]any{ids, batch}, fields...)},
			// 由既有 updated_at 触发器更新同步游标，保留 fileCreatedAt / localDateTime。
			{`UPDATE asset SET "updatedAt"=clock_timestamp() WHERE id=ANY($1::uuid[])`, []any{ids}},
		}
		for _, step := range steps {
			tag, err := tx.Exec(ctx, step.sql, step.args...)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != int64(len(ids)) {
				return &domain.Fault{Kind: domain.Conflict, Message: "Photos or locations changed. Refresh before applying."}
			}
		}
		return nil
	})
}

// 普通单张或批量编辑一旦明确设置 GPS，解除补位锁并保留历史，防止撤销覆盖人工位置。
const supersedeGeoFillSQL = `UPDATE asset_exif e SET ` + clearGeoFillFields + `
 FROM asset a, asset_metadata m
 WHERE a.id=e."assetId" AND a."ownerId"=$1 AND a.id=ANY($2::uuid[])
 AND m."assetId"=a.id AND m.key='fork.geo-fill' AND 'fork.geo-fill'=ANY(e."lockedProperties")`
