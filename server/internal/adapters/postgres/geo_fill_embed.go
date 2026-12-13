package postgres

import (
	"bytes"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.GeoFillOriginalStore = (*MediaStore)(nil)

func geoFillOriginalChanged() error {
	return &domain.Fault{Kind: domain.Conflict, Message: "Confirmed location or original version changed"}
}

// ReadGeoFillOriginal 只从已确认的本人资产取坐标。外部库可能用路径或客户端摘要标识资产，必须另取完整文件证据。
func (s *MediaStore) ReadGeoFillOriginal(ctx context.Context, owner, id, batch, operation string) (ports.GeoFillOriginal, error) {
	return readGeoFillOriginal(ctx, s.pool, owner, id, batch, operation)
}

func readGeoFillOriginal(ctx context.Context, db sqlcgen.DBTX, owner, id, batch, operation string) (ports.GeoFillOriginal, error) {
	state := ports.GeoFillOriginal{Batch: batch, Operation: operation}
	err := db.QueryRow(ctx, `SELECT a."updateId"::text,coalesce(v.revision,0),e.latitude,e.longitude,
 m.value->'embedded'='true'::jsonb,
 coalesce(v."fileSHA1",a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END,i."fileSHA1"),
 coalesce(v."fileSHA256",i."fileSHA256")
 FROM asset a JOIN asset_exif e ON e."assetId"=a.id
 JOIN asset_metadata m ON m."assetId"=a.id AND m.key='fork.geo-fill'
 LEFT JOIN fork_asset_version v ON v."assetId"=a.id AND v.current
 LEFT JOIN fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=1 AND i.status='ready'
 WHERE `+geoFillOwner+` AND a.id=$2 AND `+geoFillMatched+` AND m.value->>'batch'=$3
 AND (m.value->'embedded'='true'::jsonb)=coalesce(v.id=$4::uuid,false)`, owner, id, batch, operation).
		Scan(&state.SourceVersion, &state.Revision, &state.Latitude, &state.Longitude, &state.Embedded, &state.SHA1, &state.SHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return state, geoFillOriginalChanged()
	}
	return state, err
}

func (s *MediaStore) CommitGeoFillOriginal(ctx context.Context, source domain.AssetDetail, state ports.GeoFillOriginal, binding domain.ContentBinding, path string) error {
	return s.replacePhotoEditOriginal(ctx, source, state.Operation, state.Revision, binding, source.OriginalName, path, state.SourceVersion, &state)
}

// markGeoFillEmbedded 沿用确认、撤销的 asset → asset_exif → asset_metadata 锁序。后续内容切换或配额失败时，标记也一并回滚。
func markGeoFillEmbedded(ctx context.Context, tx pgx.Tx, source domain.AssetDetail, state ports.GeoFillOriginal, previousSHA256 []byte) error {
	if state.Embedded || len(state.SHA256) != 32 || !bytes.Equal(previousSHA256, state.SHA256) {
		return geoFillOriginalChanged()
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT "assetId" FROM asset_exif WHERE "assetId"=$1 FOR UPDATE`, source.ID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return geoFillOriginalChanged()
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE asset_metadata m SET value=jsonb_set(m.value,'{embedded}','true'::jsonb)
 FROM asset a JOIN asset_exif e ON e."assetId"=a.id
 WHERE `+geoFillOwner+` AND a.id=$2 AND a."updateId"=$3 AND e.latitude=$4 AND e.longitude=$5
 AND m."assetId"=a.id AND m.key='fork.geo-fill' AND m.value->>'batch'=$6
 AND m.value->'embedded'='false'::jsonb AND `+geoFillMatched,
		source.OwnerID, source.ID, state.SourceVersion, state.Latitude, state.Longitude, state.Batch)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return geoFillOriginalChanged()
	}
	return nil
}

// 更换为工作台上传的另一原片时，原有补位记录只属于旧版本。普通手动定位和日期编辑锁不受影响。
func clearReplacedGeoFill(ctx context.Context, tx pgx.Tx, id string) error {
	if _, err := tx.Exec(ctx, `UPDATE asset_exif e SET
 latitude=CASE WHEN `+geoFillMatched+` THEN NULL ELSE e.latitude END,
 longitude=CASE WHEN `+geoFillMatched+` THEN NULL ELSE e.longitude END,`+clearGeoFillFields+`
 FROM asset_metadata m
 WHERE e."assetId"=$1 AND m."assetId"=e."assetId" AND m.key='fork.geo-fill' AND 'fork.geo-fill'=ANY(e."lockedProperties")`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM asset_metadata WHERE "assetId"=$1 AND key='fork.geo-fill'`, id)
	return err
}
