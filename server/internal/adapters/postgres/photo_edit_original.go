package postgres

import (
	"bytes"
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
)

// PhotoEditOriginalRevision 返回本人当前内容版本及源身份；未发布的恢复检查点不冒充当前版本。
func (s *MediaStore) PhotoEditOriginalRevision(ctx context.Context, owner, id, operation string) (int64, string, bool, error) {
	var revision int64
	var sourceVersion string
	var applied bool
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT revision FROM fork_asset_version WHERE "assetId"=a.id AND current),0),a."updateId"::text,EXISTS(SELECT 1 FROM fork_asset_version WHERE "assetId"=a.id AND id=$3::uuid) FROM asset a WHERE a.id=$1::uuid AND a."ownerId"=$2::uuid AND a."deletedAt" IS NULL`, id, owner, operation).Scan(&revision, &sourceVersion, &applied)
	return revision, sourceVersion, applied, err
}

// PreservePhotoEditOriginal 先保留完整可还原原片，但不发布当前引用或移动路径，避免改变共用源的其他资产。
// 中断后重试复用检查点；原源发生变化时只接受新核验的证据，旧检查点继续保留。
func (s *MediaStore) PreservePhotoEditOriginal(ctx context.Context, source domain.AssetDetail, binding domain.ContentBinding, sourceVersion string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(851)`); err != nil {
		return err
	}
	if _, err = q.LockContentAsset(ctx, sqlcgen.LockContentAssetParams{ID: source.ID, OwnerId: source.OwnerID}); err != nil {
		return err
	}
	row, err := q.AssetDetail(ctx, source.ID)
	if err != nil {
		return err
	}
	hash := assetReadModel(row).Hash
	if !bytes.Equal(hash, source.Hash) || row.OriginalPath != source.OriginalPath || row.DeletedAt != nil || row.UpdateId != sourceVersion {
		return &domain.Fault{Kind: domain.Conflict, Message: "Original source changed; refresh before applying"}
	}
	expectedHash := row.Checksum
	if row.BackupChecksum != nil {
		expectedHash = row.BackupChecksum
	} else if row.LibraryId != nil {
		expectedHash = row.ContentChecksum
	}
	if len(expectedHash) == 0 {
		if err = tx.QueryRow(ctx, `SELECT "fileSHA1" FROM fork_content_index WHERE "assetId"=$1::uuid AND "fingerprintVersion"=1 AND status='ready'`, source.ID).Scan(&expectedHash); err != nil {
			return err
		}
	}
	if !bytes.Equal(expectedHash, binding.Evidence.FileSHA1) {
		return &domain.Fault{Kind: domain.Conflict, Message: "Original bytes changed; verify before applying"}
	}
	var revision int64
	var digest []byte
	err = tx.QueryRow(ctx, `SELECT revision,"fileSHA256" FROM fork_asset_version WHERE "assetId"=$1::uuid ORDER BY revision DESC LIMIT 1`, source.ID).Scan(&revision, &digest)
	if err == nil && bytes.Equal(digest, binding.Evidence.FileSHA256) {
		return nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if _, err = q.LockReadyContent(ctx, binding.Object.ID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fork_asset_version("assetId","contentId",revision,"fileSHA1","fileSHA256","fileSize",recovery,current) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,false)`, source.ID, binding.Object.ID, revision+1, binding.Evidence.FileSHA1, binding.Evidence.FileSHA256, binding.Evidence.Size, binding.Evidence.Recovery)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ReplacePhotoEditOriginal 在资产/对象锁内执行 CAS，切换本人唯一逻辑路径，保留旧原片及外部源路径。
// operation 是请求作用域内的持久幂等身份；重试不重复追加版本或计费，显式再应用旧编辑须使用新请求身份。
func (s *MediaStore) ReplacePhotoEditOriginal(ctx context.Context, source domain.AssetDetail, operation string, expected int64, binding domain.ContentBinding, filename, logicalPath, sourceVersion string) error {
	return s.replacePhotoEditOriginal(ctx, source, operation, expected, binding, filename, logicalPath, sourceVersion, nil)
}

func (s *MediaStore) replacePhotoEditOriginal(ctx context.Context, source domain.AssetDetail, operation string, expected int64, binding domain.ContentBinding, filename, logicalPath, sourceVersion string, geo *ports.GeoFillOriginal) error {
	if !filepath.IsAbs(logicalPath) || logicalPath == source.OriginalPath {
		return errors.New("Independent original path required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(851)`); err != nil {
		return err
	}
	if _, err = q.LockContentAsset(ctx, sqlcgen.LockContentAssetParams{ID: source.ID, OwnerId: source.OwnerID}); err != nil {
		return err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fork_asset_version WHERE id=$1::uuid AND "assetId"=$2::uuid)`, operation, source.ID).Scan(&applied); err != nil {
		return err
	}
	if applied {
		if geo != nil {
			state, cause := readGeoFillOriginal(ctx, tx, source.OwnerID, source.ID, geo.Batch, operation)
			if cause != nil {
				return cause
			}
			if !state.Embedded {
				return geoFillOriginalChanged()
			}
		}
		return nil
	}
	row, err := q.AssetDetail(ctx, source.ID)
	if err != nil {
		return err
	}
	hash := assetReadModel(row).Hash
	if row.Type != "IMAGE" || (row.Visibility != "timeline" && row.Visibility != "archive") || row.DeletedAt != nil || row.IsOffline || row.LivePhotoVideoId != nil || !bytes.Equal(hash, source.Hash) || row.OriginalPath != source.OriginalPath {
		return &domain.Fault{Kind: domain.Conflict, Message: "Original photo changed; refresh before applying"}
	}
	previous, err := q.CurrentContentVersion(ctx, source.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		if expected != 0 || row.UpdateId != sourceVersion {
			return &domain.Fault{Kind: domain.Conflict, Message: "Original source changed"}
		}
		err = tx.QueryRow(ctx, `SELECT revision,"fileSize","fileSHA256" FROM fork_asset_version WHERE "assetId"=$1::uuid ORDER BY revision DESC LIMIT 1`, source.ID).Scan(&previous.Revision, &previous.FileSize, &previous.FileSHA256)
	} else if err == nil && previous.Revision != expected {
		return &domain.Fault{Kind: domain.Conflict, Message: "Original content revision changed"}
	}
	if err != nil {
		return err
	}
	if geo != nil {
		if err = markGeoFillEmbedded(ctx, tx, source, *geo, previous.FileSHA256); err != nil {
			return err
		}
	}
	// 源的手机备份引用仍需旧底稿；没有已有快照时拒绝切换，不能让触发器把它们指向编辑后的字节。
	var unprotected bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset b WHERE b."backupSourceId"=$1::uuid AND NOT EXISTS(SELECT 1 FROM fork_iphone_source_snapshot s WHERE s."sourceId"=$1::uuid AND s.checksum=b."contentChecksum"))`, source.ID).Scan(&unprotected); err != nil {
		return err
	}
	if unprotected {
		return &domain.Fault{Kind: domain.Conflict, Message: "Referenced originals require retained source snapshots before replacement"}
	}
	if _, err = q.LockReadyContent(ctx, binding.Object.ID); err != nil {
		return err
	}
	if err = q.RetainPreviousContentVersion(ctx, source.ID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fork_asset_version(id,"assetId","contentId",revision,"fileSHA1","fileSHA256","fileSize",recovery) VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8)`, operation, source.ID, binding.Object.ID, previous.Revision+1, binding.Evidence.FileSHA1, binding.Evidence.FileSHA256, binding.Evidence.Size, binding.Evidence.Recovery)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return &domain.Fault{Kind: domain.Conflict, Message: "Original operation identity is already used"}
		}
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE asset SET checksum=$2,"checksumAlgorithm"='sha1',"contentChecksum"=CASE WHEN "libraryId" IS NOT NULL THEN $2 ELSE "contentChecksum" END,"originalFileName"=$3,"isEdited"=CASE WHEN $5 THEN "isEdited" ELSE false END,"backupChecksum"=NULL,"backupMetadata"=NULL,"backupSourceId"=NULL,"backupOriginalPath"=COALESCE("backupOriginalPath","originalPath"),"originalPath"=$4,"fileModifiedAt"=clock_timestamp(),"updatedAt"=clock_timestamp() WHERE id=$1::uuid`, source.ID, binding.Evidence.FileSHA1, filename, logicalPath, geo != nil)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return &domain.Fault{Kind: domain.Conflict, Message: "An identical photo already exists in this account"}
		}
		return err
	}
	if geo == nil {
		if err = clearReplacedGeoFill(ctx, tx, source.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM asset_edit WHERE "assetId"=$1::uuid`, source.ID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE asset_exif SET "fileSizeInByte"=$2 WHERE "assetId"=$1::uuid`, source.ID, binding.Evidence.Size); err != nil {
		return err
	}
	if row.LibraryId == nil {
		tag, cause := tx.Exec(ctx, `UPDATE "user" SET "quotaUsageInBytes"=greatest(0,"quotaUsageInBytes"+$2) WHERE id=$1::uuid AND ("quotaSizeInBytes" IS NULL OR "quotaUsageInBytes"+$2<="quotaSizeInBytes")`, source.OwnerID, binding.Evidence.Size-previous.FileSize)
		if cause != nil {
			return cause
		}
		if tag.RowsAffected() != 1 {
			return &domain.Fault{Kind: domain.Conflict, Message: "Quota has been exceeded"}
		}
	}
	return tx.Commit(ctx)
}
