package postgres

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"reflect"
	"time"
)

// WorkerTimelineAsset 在 ctx 下保留原左连EXIF和全部状态，不提前用发现条件隐藏显式任务资产。
func (s *IdentityStore) WorkerTimelineAsset(ctx context.Context, id string) (*ports.WorkerTimelineAsset, error) {
	var a ports.WorkerTimelineAsset
	err := s.pool.QueryRow(ctx, `SELECT a.id,a.type,a."originalPath",a."originalFileName",a."checksumAlgorithm",a."deletedAt",a."isOffline",a."isExternal",a."backupChecksum",a."backupMetadata",a."contentChecksum",a."backupSourceId",a."createdAt",a."fileCreatedAt",a."localDateTime",e."dateTimeOriginal",e."timeZone",e.make,e.model,e."lockedProperties",NOT EXISTS(SELECT 1 FROM asset_job_status j WHERE j."assetId"=a.id AND j."metadataExtractedAt" IS NOT NULL),e."assetId" IS NULL FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1`, id).Scan(&a.ID, &a.Type, &a.OriginalPath, &a.OriginalFileName, &a.ChecksumAlgorithm, &a.DeletedAt, &a.IsOffline, &a.IsExternal, &a.BackupChecksum, &a.BackupMetadata, &a.ContentChecksum, &a.BackupSourceID, &a.CreatedAt, &a.FileCreatedAt, &a.LocalDateTime, &a.DateTimeOriginal, &a.TimeZone, &a.Make, &a.Model, &a.LockedProperties, &a.Initial, &a.MissingExif)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	a.CreatedAt = a.CreatedAt.Truncate(time.Millisecond)
	a.FileCreatedAt = a.FileCreatedAt.Truncate(time.Millisecond)
	a.LocalDateTime = a.LocalDateTime.Truncate(time.Millisecond)
	if a.DateTimeOriginal != nil {
		v := a.DateTimeOriginal.Truncate(time.Millisecond)
		a.DateTimeOriginal = &v
	}
	return &a, nil
}

// WorkerTimelineSaved 读取原两份协议文档，缺失不伪造空对象，保留JSON null与原有扩展字段。
func (s *IdentityStore) WorkerTimelineSaved(ctx context.Context, id string) (ports.WorkerTimelineSaved, error) {
	var out ports.WorkerTimelineSaved
	rows, err := s.pool.Query(ctx, `SELECT key,value FROM asset_metadata WHERE "assetId"=$1 AND key IN('fork.timeline-date-freeze','fork.timeline-date-provenance')`, id)
	if err != nil {
		return out, workerStoreFailure(err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err = rows.Scan(&key, &raw); err != nil {
			return out, workerStoreFailure(err)
		}
		if key == "fork.timeline-date-freeze" {
			out.Record = raw
		} else {
			out.Manual = raw
		}
	}
	return out, workerStoreFailure(rows.Err())
}

// WorkerTimelineSidecar 取原首个任意版本sidecar，不额外筛选edited或排序。
func (s *IdentityStore) WorkerTimelineSidecar(ctx context.Context, id string) (*string, error) {
	var path string
	err := s.pool.QueryRow(ctx, `SELECT path FROM asset_file WHERE "assetId"=$1 AND type='sidecar' LIMIT 1`, id).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &path, workerStoreFailure(err)
}

// workerTimelineProtectionQuery 沿原先引用再upload-origin的两个独立查询，事务内外复用同一条件和顺序。
func workerTimelineProtectionQuery(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, asset ports.WorkerTimelineAsset) (bool, error) {
	var reference, upload bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset WHERE "backupSourceId"=$1 OR("originalPath"=$2 AND id!=$1) LIMIT 1)`, asset.ID, asset.OriginalPath).Scan(&reference)
	if err != nil {
		return false, workerStoreFailure(err)
	}
	err = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fork_iphone_upload_origin WHERE "assetId"=$1)`, asset.ID).Scan(&upload)
	return reference || upload, workerStoreFailure(err)
}

// WorkerTimelineProtected 不把检查结果缓存到最终发布；真正替换前在851事务锁下重查引用。
func (s *IdentityStore) WorkerTimelineProtected(ctx context.Context, asset ports.WorkerTimelineAsset) (bool, error) {
	return workerTimelineProtectionQuery(ctx, s.pool, asset)
}

// workerTimelineLocal 从协议中的UTC瞬间和合法IANA/固定时区还原原Luxon的本地墙钟及偏移。
func workerTimelineLocal(date ports.WorkerTimelineDate) (time.Time, time.Time, string, error) {
	instant, err := time.Parse(time.RFC3339Nano, date["instant"].(string))
	if err != nil {
		return time.Time{}, time.Time{}, "", err
	}
	location, err := config.BackupTimeLocation(date["timeZone"].(string))
	if err != nil {
		return time.Time{}, time.Time{}, "", err
	}
	local := instant.In(location)
	wall := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), time.UTC)
	return instant, wall, local.Format("-07:00"), nil
}

// LockWorkerTimelineDate 沿原独立日期事务核对EXIF快照并保存锁/日期/首次provenance；丢失EXIF行也算日期竞争。
func (s *IdentityStore) LockWorkerTimelineDate(ctx context.Context, asset ports.WorkerTimelineAsset, date ports.WorkerTimelineDate, record json.RawMessage) error {
	instant, wall, zone, err := workerTimelineLocal(date)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer tx.Rollback(ctx)
	var current *time.Time
	var locked []string
	err = tx.QueryRow(ctx, `SELECT "dateTimeOriginal","lockedProperties" FROM asset_exif WHERE "assetId"=$1 FOR UPDATE`, asset.ID).Scan(&current, &locked)
	if errors.Is(err, pgx.ErrNoRows) && asset.Initial && asset.MissingExif {
		// 首次接入允许尚无 EXIF 行；并发创建时重新读取，不能覆盖他人写入。
		tag, e := tx.Exec(ctx, `INSERT INTO asset_exif("assetId") VALUES($1) ON CONFLICT DO NOTHING`, asset.ID)
		if e != nil {
			return workerStoreFailure(e)
		}
		if tag.RowsAffected() != 1 {
			return errors.New("TIMELINE_DATE_CHANGED")
		}
		err = nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("TIMELINE_DATE_CHANGED")
	}
	if err != nil {
		return workerStoreFailure(err)
	}
	if current != nil {
		v := current.Truncate(time.Millisecond)
		current = &v
	}
	if !reflect.DeepEqual(current, asset.DateTimeOriginal) || !reflect.DeepEqual(locked, asset.LockedProperties) {
		return errors.New("TIMELINE_DATE_CHANGED")
	}
	unique := make([]string, 0, len(locked)+1)
	seen := map[string]bool{}
	for _, key := range append(locked, "dateTimeOriginal") {
		if !seen[key] {
			unique = append(unique, key)
			seen[key] = true
		}
	}
	locked = unique
	if _, err = tx.Exec(ctx, `INSERT INTO asset_exif("assetId","dateTimeOriginal","timeZone","lockedProperties")VALUES($1,$2,$3,$4) ON CONFLICT("assetId")DO UPDATE SET "dateTimeOriginal"=EXCLUDED."dateTimeOriginal","timeZone"=EXCLUDED."timeZone","lockedProperties"=EXCLUDED."lockedProperties"`, asset.ID, instant, zone, locked); err != nil {
		return workerStoreFailure(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE asset SET "fileCreatedAt"=$2,"localDateTime"=$3 WHERE id=$1`, asset.ID, instant, wall); err != nil {
		return workerStoreFailure(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO asset_metadata("assetId",key,value)VALUES($1,'fork.timeline-date-freeze',$2)ON CONFLICT("assetId",key)DO NOTHING`, asset.ID, record); err != nil {
		return workerStoreFailure(err)
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// SaveWorkerTimelineRecord 独立upsert prepared/embedded文档；数据库提交失败保留已经创建的文件恢复证据。
func (s *IdentityStore) SaveWorkerTimelineRecord(ctx context.Context, id string, record json.RawMessage) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO asset_metadata("assetId",key,value)VALUES($1,'fork.timeline-date-freeze',$2)ON CONFLICT("assetId",key)DO UPDATE SET value=EXCLUDED.value`, id, record)
	return workerStoreFailure(err)
}

// workerTimelineUpdate 复用原发布/恢复逐项SQL顺序，manual写入不覆盖其他人工字段；db可以是连接池或已锁定事务。
func workerTimelineUpdate(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, id string, plan ports.WorkerTimelinePlan, signature string, manual, record json.RawMessage, publishing bool) error {
	// 保留 plan.signature 的发布前语义，单独记录替换后的文件身份。
	var receipt map[string]json.RawMessage
	if err := json.Unmarshal(record, &receipt); err != nil {
		return err
	}
	if receipt == nil {
		return errors.New("Invalid timeline receipt")
	}
	receipt["publishedSignature"], _ = json.Marshal(signature)
	record, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	checksum, err := hex.DecodeString(plan.AfterChecksum)
	if err != nil {
		return err
	}
	for _, statement := range []struct {
		sql  string
		args []any
	}{{`UPDATE asset SET "contentChecksum"=$2 WHERE id=$1`, []any{id, checksum}}, {`UPDATE asset_exif SET "fileSizeInByte"=$2 WHERE "assetId"=$1`, []any{id, plan.AfterSize}}, {`UPDATE fork_iphone_image_fingerprint SET "fileChecksum"=$2,signature=$3 WHERE "assetId"=$1`, []any{id, checksum, signature}}} {
		if _, err = db.Exec(ctx, statement.sql, statement.args...); err != nil {
			return workerStoreFailure(err)
		}
	}
	if publishing {
		if _, err = db.Exec(ctx, `UPDATE asset_metadata SET value=$2 WHERE "assetId"=$1 AND key='fork.timeline-date-freeze'`, id, record); err != nil {
			return workerStoreFailure(err)
		}
	}
	if len(manual) > 0 && string(manual) != "null" {
		var value map[string]any
		if err = json.Unmarshal(manual, &value); err != nil {
			return err
		}
		value["embeddedFileWritePending"] = false
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, err = db.Exec(ctx, `UPDATE asset_metadata SET value=$2 WHERE "assetId"=$1 AND key='fork.timeline-date-provenance'`, id, raw); err != nil {
			return workerStoreFailure(err)
		}
	}
	if !publishing {
		_, err = db.Exec(ctx, `INSERT INTO asset_metadata("assetId",key,value)VALUES($1,'fork.timeline-date-freeze',$2)ON CONFLICT("assetId",key)DO UPDATE SET value=EXCLUDED.value`, id, record)
	}
	return workerStoreFailure(err)
}

// RecoverWorkerTimelineDate 沿原崩溃恢复分别提交内容/大小/指纹/人工日期/embedded记录，不伪装为整组事务。
func (s *IdentityStore) RecoverWorkerTimelineDate(ctx context.Context, id string, plan ports.WorkerTimelinePlan, signature string, manual, record json.RawMessage) error {
	return workerTimelineUpdate(ctx, s.pool, id, plan, signature, manual, record, false)
}

// PublishWorkerTimelineDate 取得原851事务锁并锁定资产/日期，重查引用和原inode签名后才执行publish；提交失败留prepared供恢复。
func (s *IdentityStore) PublishWorkerTimelineDate(ctx context.Context, asset ports.WorkerTimelineAsset, date ports.WorkerTimelineDate, plan ports.WorkerTimelinePlan, manual, record json.RawMessage, publish func() error, signature func() (string, error)) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return workerStoreFailure(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(851)`); err != nil {
		return workerStoreFailure(err)
	}
	var path string
	var deleted *time.Time
	var offline bool
	if err = tx.QueryRow(ctx, `SELECT "originalPath","deletedAt","isOffline" FROM asset WHERE id=$1 FOR UPDATE`, asset.ID).Scan(&path, &deleted, &offline); err != nil {
		return workerStoreFailure(err)
	}
	var original *time.Time
	if err = tx.QueryRow(ctx, `SELECT "dateTimeOriginal" FROM asset_exif WHERE "assetId"=$1 FOR UPDATE`, asset.ID).Scan(&original); err != nil {
		return workerStoreFailure(err)
	}
	protected, err := workerTimelineProtectionQuery(ctx, tx, asset)
	if err != nil {
		return err
	}
	instant, _, _, err := workerTimelineLocal(date)
	if err != nil {
		return err
	}
	if protected || path != asset.OriginalPath || deleted != nil || offline || original == nil || !original.Truncate(time.Millisecond).Equal(instant.Truncate(time.Millisecond)) {
		return errors.New("TIMELINE_ASSET_CHANGED")
	}
	before, err := signature()
	if err != nil {
		return err
	}
	if before != plan.Signature {
		return errors.New("TIMELINE_FILE_CHANGED")
	}
	if err = publish(); err != nil {
		return err
	}
	after, err := signature()
	if err != nil {
		return err
	}
	if err = workerTimelineUpdate(ctx, tx, asset.ID, plan, after, manual, record, true); err != nil {
		return err
	}
	return workerStoreFailure(tx.Commit(ctx))
}

// SaveTimelineNotice 保存只读核验时的受信警告，不改变日期锁或原片版本。
func (s *IdentityStore) SaveTimelineNotice(ctx context.Context, id string, notes []string) error {
	raw, err := json.Marshal(notes)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO asset_metadata("assetId",key,value) VALUES($1,'fork.timeline-date-warning',jsonb_build_object('warnings',$2::jsonb)) ON CONFLICT("assetId",key) DO UPDATE SET value=EXCLUDED.value WHERE asset_metadata.value IS DISTINCT FROM EXCLUDED.value`, id, raw)
	return workerStoreFailure(err)
}
