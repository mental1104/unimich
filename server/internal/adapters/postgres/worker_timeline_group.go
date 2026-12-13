package postgres

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 仅放行已固定在独立快照上的直接引用。任意同路径资产都必须参与检查，不能按可见性或在线状态先过滤。
func (s *WorkerTimelineStore) timelineGroup(ctx context.Context, tx pgx.Tx, asset ports.WorkerTimelineAsset, date ports.WorkerTimelineDate, lock bool) (map[string]string, bool, error) {
	var linked, upload bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset WHERE "backupSourceId"=$1 OR ("originalPath"=$2 AND id!=$1)),EXISTS(SELECT 1 FROM fork_iphone_upload_origin WHERE "assetId"=$1)`, asset.ID, asset.OriginalPath).Scan(&linked, &upload)
	if err != nil {
		return nil, true, workerStoreFailure(err)
	}
	if upload || !linked {
		return nil, upload, nil
	}
	if s.ReadSnapshot == nil || len(asset.ContentChecksum) != sha1.Size {
		return nil, true, nil
	}
	instant, wall, _, err := workerTimelineLocal(date)
	if err != nil {
		return nil, true, err
	}
	// 全组按 id 锁定。固定快照、恢复配方与校验和必须在发布前后继续对应同一组。
	query := `SELECT a.id, a."backupMetadata",a."backupChecksum",
 coalesce(a."backupSourceId"=s.id AND a."originalPath"=s."originalPath" AND a."contentChecksum"=s."contentChecksum"
 AND s."contentChecksum"=$3 AND s."originalPath"=$2 AND s."backupSourceId" IS NULL AND s."backupChecksum" IS NULL
 AND s."checksumAlgorithm"='sha1-path' AND s."isExternal" AND s.type='IMAGE' AND a.type='IMAGE'
 AND a."ownerId"=s."ownerId" AND a."libraryId"=s."libraryId" AND s."deletedAt" IS NULL AND NOT s."isOffline"
 AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a."localDateTime"=s."localDateTime" AND s."localDateTime"=$4
 AND NOT EXISTS(SELECT FROM asset child WHERE child."backupSourceId"=a.id)
 AND NOT EXISTS(SELECT FROM fork_asset_version v WHERE v."assetId" IN (s.id,a.id) AND v.current)
 AND NOT EXISTS(SELECT FROM asset_metadata m WHERE m."assetId"=a.id AND m.key='fork.timeline-date-freeze' AND m.value->>'phase' IN ('prepared','embedded')),false)
 FROM asset a JOIN asset s ON s.id=$1 WHERE (a."backupSourceId"=$1 OR (a."originalPath"=$2 AND a.id!=$1)) ORDER BY a.id`
	if lock {
		query += " FOR UPDATE OF a"
	}
	rows, err := tx.Query(ctx, query, asset.ID, asset.OriginalPath, asset.ContentChecksum, wall)
	if err != nil {
		return nil, true, workerStoreFailure(err)
	}
	type member struct {
		id               string
		recipe, checksum []byte
	}
	var refs []member
	defer rows.Close()
	for rows.Next() {
		var r member
		var ok bool
		if err = rows.Scan(&r.id, &r.recipe, &r.checksum, &ok); err != nil {
			return nil, true, err
		}
		if !ok || len(r.recipe) == 0 || len(r.checksum) != sha1.Size {
			return nil, true, nil
		}
		refs = append(refs, r)
	}
	if err = rows.Err(); err != nil {
		return nil, true, err
	}
	if len(refs) == 0 {
		return nil, true, nil
	}
	// 旧日期锁可能将 UTC 当成本地时间。出现手机时间与锁定瞬间不符时，不能仅凭库内一致就改写共享源。
	for _, ref := range refs {
		var stamp *string
		q := `SELECT value->>'createdAt' FROM asset_metadata WHERE "assetId"=$1 AND key='mobile-app'`
		if lock {
			q += " FOR UPDATE"
		}
		err = tx.QueryRow(ctx, q, ref.id).Scan(&stamp)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, true, err
		}
		if stamp != nil {
			mobile, e := time.Parse(time.RFC3339Nano, *stamp)
			if e != nil || !mobile.Truncate(time.Second).Equal(instant.Truncate(time.Second)) {
				return nil, true, nil
			}
		}
	}
	var path string
	snapshot := `SELECT path FROM fork_iphone_source_snapshot WHERE "sourceId"=$1 AND checksum=$2`
	if lock {
		snapshot += " FOR UPDATE"
	}
	err = tx.QueryRow(ctx, snapshot, asset.ID, asset.ContentChecksum).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) || path == asset.OriginalPath {
		return nil, true, nil
	}
	if err != nil {
		return nil, true, err
	}
	check := `SELECT e."dateTimeOriginal", t.status,t."errorMessage" FROM asset_exif e JOIN fork_asset_task_status t ON t."assetId"=e."assetId" AND t."taskName"='timeline-date-freeze' WHERE e."assetId"=$1`
	if lock {
		check += " FOR UPDATE OF e,t"
	}
	for _, r := range refs {
		var taken *time.Time
		var status string
		var reason *string
		err = tx.QueryRow(ctx, check, r.id).Scan(&taken, &status, &reason)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, true, nil
		}
		if err != nil {
			return nil, true, err
		}
		// 兼容仅按图库日期完成的受保护引用，仍逐一核验时间、快照和恢复配方。
		eligible := reason != nil && ((status == "skipped" && *reason == string(domain.TimelineExifProtected)) || (status == "completed" && *reason == "TIMELINE_DISPLAY_DATE/"+string(domain.TimelineExifProtected)))
		if taken == nil || !taken.Equal(instant) || !eligible {
			return nil, true, nil
		}
	}
	data, err := s.ReadSnapshot(ctx, asset.ID, path, asset.ContentChecksum)
	if err != nil {
		return nil, true, ctx.Err()
	}
	result := make(map[string]string, len(refs))
	for _, r := range refs {
		original, err := domain.RestoreBackupImage(data, r.recipe)
		digest := sha1.Sum(original)
		if err != nil || !bytes.Equal(digest[:], r.checksum) {
			return nil, true, nil
		}
		recipe := sha256.Sum256(r.recipe)
		result[r.id] = hex.EncodeToString(r.checksum) + ":" + hex.EncodeToString(recipe[:])
	}
	return result, false, nil
}

func (s *WorkerTimelineStore) WorkerTimelineGroup(ctx context.Context, a ports.WorkerTimelineAsset, date ports.WorkerTimelineDate) (map[string]string, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, true, err
	}
	defer tx.Rollback(ctx)
	return s.timelineGroup(ctx, tx, a, date, false)
}

// ConfirmWorkerTimelineGroup 只记录只读核验，不生成写入计划、不改原片和备份。
func (s *WorkerTimelineStore) ConfirmWorkerTimelineGroup(ctx context.Context, asset ports.WorkerTimelineAsset, date ports.WorkerTimelineDate, expected map[string]string, checksum func() (string, error)) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(851)"); err != nil {
		return workerStoreFailure(err)
	}
	instant, _, _, err := workerTimelineLocal(date)
	if err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRow(ctx, `SELECT e."dateTimeOriginal"=$2 AND m.value->>'phase'='locked' AND m.value->'date'=$3::jsonb
 FROM asset a JOIN asset_exif e ON e."assetId"=a.id JOIN asset_metadata m ON m."assetId"=a.id
 WHERE a.id=$1 AND m.key='fork.timeline-date-freeze' FOR UPDATE OF a,e,m`, asset.ID, instant, date).Scan(&valid)
	if err != nil {
		return workerStoreFailure(err)
	}
	members, protected, err := s.timelineGroup(ctx, tx, asset, date, true)
	if err != nil {
		return err
	}
	if !valid || protected || len(members) == 0 || !reflect.DeepEqual(members, expected) {
		return errors.New("TIMELINE_ASSET_CHANGED")
	}
	sum, err := checksum()
	if err != nil {
		return err
	}
	if sum != hex.EncodeToString(asset.ContentChecksum) {
		return errors.New("TIMELINE_FILE_CHANGED")
	}
	proof, err := json.Marshal(map[string]any{"checksum": sum, "members": members, "tag": "EXIF:IFD0:DateTimeOriginal"})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE asset_metadata SET value=jsonb_set(value,'{verifiedShared}',$2::jsonb) WHERE "assetId"=$1 AND key='fork.timeline-date-freeze'`, asset.ID, proof)
	if err != nil {
		return workerStoreFailure(err)
	}
	return finishTimelineGroup(ctx, tx, members)
}
