package application

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"path/filepath"
	"reflect"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIphoneSourceRefresh 沿原源复核状态机更新不可变引用；它永远不覆盖NAS原片，只可能创建新的历史手机版本。
type WorkerIphoneSourceRefresh struct {
	store  ports.WorkerIphoneSourceRefreshStore
	files  ports.WorkerIphoneSourceRefreshFiles
	reader ports.WorkerIphoneReferenceImageReader
	config func() (*ports.WorkerIphoneReferenceConfig, error)
}

// NewWorkerIphoneSourceRefresh 借用当前配置和严格图像/pin能力；构造不读图库、不启动消费或扫描。
func NewWorkerIphoneSourceRefresh(store ports.WorkerIphoneSourceRefreshStore, files ports.WorkerIphoneSourceRefreshFiles, reader ports.WorkerIphoneReferenceImageReader, config func() (*ports.WorkerIphoneReferenceConfig, error)) *WorkerIphoneSourceRefresh {
	return &WorkerIphoneSourceRefresh{store, files, reader, config}
}

// workerIphoneSourceWithin 复现原relative边界判断，不把同名前缀或父目录误认为导入子目录。
func workerIphoneSourceWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && (relative == "." || filepath.IsLocal(relative))
}

// workerIphoneSourceAvailable 只检查原归属/在线/删除/恢复引用条件，不新增isExternal/type过滤。
func workerIphoneSourceAvailable(source *ports.WorkerIphoneReferenceServiceAsset, library *ports.WorkerIphoneReferenceLibrary, id string) bool {
	return source != nil && source.OwnerID == library.OwnerID && source.LibraryID != nil && *source.LibraryID == id && source.DeletedAt == nil && !source.IsOffline && source.BackupChecksum == nil && source.BackupSourceID == nil
}

// workerIphoneSourceRollback 保留原清理失败的AggregateError公开message，并提供两项根因，不把失败清理伪造为成功。
type workerIphoneSourceRollback struct{ original, cleanup error }

// Error 返回原源服务的固定回滚失败文本，避免将两项Go错误串拼为不同failedReason。
func (e *workerIphoneSourceRollback) Error() string {
	return "Original upload recovery rollback failed"
}

// Unwrap 同时保留原失败和清理失败，便于区分取消、权限和数据库错误。
func (e *workerIphoneSourceRollback) Unwrap() []error { return []error{e.original, e.cleanup} }

// RefreshWorkerIphoneReferenceSource 锁外获取完整证据，851事务内先源后引用锁定，精确验证快照/原始SHA1后才发布证明GUC。
func (s *WorkerIphoneSourceRefresh) RefreshWorkerIphoneReferenceSource(ctx context.Context, id string) (result ports.WorkerIphoneSourceRefreshResult, err error) {
	cfg, err := s.config()
	if err != nil {
		return result, err
	}
	if cfg == nil {
		return result, errors.New("Backup source refresh is not configured")
	}
	library, err := s.store.SourceRefreshLibrary(ctx, cfg.LibraryID)
	if err != nil {
		return result, err
	}
	if library == nil {
		return result, errors.New("no result")
	}
	if library.DeletedAt != nil {
		return result, errors.New("Backup source library is deleted")
	}
	imports := make([]string, len(library.ImportPaths))
	for i, path := range library.ImportPaths {
		imports[i], err = s.files.RealWorkerIphoneReferencePath(ctx, path)
		if err != nil {
			return result, err
		}
	}
	if cfg.SnapshotRoot == "" {
		return result, errors.New("Backup source snapshot root is not configured")
	}
	root, err := filepath.Abs(cfg.SnapshotRoot)
	if err != nil {
		return result, err
	}
	if !filepath.IsAbs(cfg.SnapshotRoot) || cfg.SnapshotRoot != root {
		return result, errors.New("Unsafe backup snapshot root")
	}
	for _, path := range imports {
		if workerIphoneSourceWithin(path, root) || workerIphoneSourceWithin(root, path) {
			return result, errors.New("Unsafe backup snapshot root")
		}
	}
	initial, err := s.store.SourceRefreshAsset(ctx, id)
	if err != nil {
		return result, err
	}
	if initial == nil {
		return result, errors.New("no result")
	}
	if !workerIphoneSourceAvailable(initial, library, cfg.LibraryID) {
		return result, errors.New("Backup source ownership or availability changed")
	}
	inside := false
	for _, path := range imports {
		inside = inside || workerIphoneSourceWithin(path, initial.OriginalPath)
	}
	if !inside {
		return result, errors.New("Backup source is outside library imports")
	}
	image, err := s.reader.ReadWorkerIphoneReferenceImage(ctx, initial.OriginalPath)
	if err != nil {
		return result, err
	}
	createdPath := ""
	err = s.store.WithWorkerIphoneSourceRefreshTransaction(ctx, func(tx ports.WorkerIphoneSourceRefreshTx) error {
		currentLibrary, e := tx.SourceRefreshLibrary(ctx, cfg.LibraryID)
		if e != nil {
			return e
		}
		if currentLibrary == nil {
			return errors.New("no result")
		}
		if currentLibrary.DeletedAt != nil || currentLibrary.OwnerID != library.OwnerID || !reflect.DeepEqual(currentLibrary.ImportPaths, library.ImportPaths) {
			return errors.New("Backup source library changed before refresh")
		}
		source, e := tx.LockSourceRefreshAsset(ctx, id)
		if e != nil {
			return e
		}
		if source == nil {
			return errors.New("no result")
		}
		if !workerIphoneSourceAvailable(source, library, cfg.LibraryID) {
			return errors.New("Backup source ownership or availability changed")
		}
		if source.OriginalPath != initial.OriginalPath {
			return errors.New("Backup source path changed before refresh")
		}
		inside := false
		for _, path := range imports {
			inside = inside || workerIphoneSourceWithin(path, source.OriginalPath)
		}
		if !inside {
			return errors.New("Backup source is outside library imports")
		}
		current, e := s.files.ReadPreparedWorkerIphoneSource(ctx, source.OriginalPath, image)
		if e != nil {
			return e
		}
		snapshot, e := s.files.CreateWorkerIphoneReferenceSnapshot(ctx, root, source.OriginalPath, source.ID, image.Checksum)
		if e != nil {
			return e
		}
		content, e := s.files.ReadWorkerIphoneReferenceSnapshot(ctx, root, snapshot.Path, image.Checksum)
		if e != nil {
			return e
		}
		digest := sha1.Sum(content)
		signature, e := s.files.WorkerIphoneSourceSignature(ctx, source.OriginalPath)
		if e != nil {
			return e
		}
		if !bytes.Equal(content, current) || hex.EncodeToString(digest[:]) != image.Checksum || signature != image.Signature {
			return errors.New("Backup source changed during refresh")
		}
		recovered, path, e := s.preserveSourceUpload(ctx, tx, *source, image.Checksum, root)
		if e != nil {
			return e
		}
		createdPath = path
		versions, e := tx.SourceRefreshVersions(ctx, id)
		if e != nil {
			return e
		}
		proved, retained, invalid := []ports.WorkerIphoneReferenceServiceAsset{}, []ports.WorkerIphoneReferenceServiceAsset{}, []ports.WorkerIphoneReferenceServiceAsset{}
		imageChanged := false
		invalidCount := 0
		for _, version := range versions {
			if version.DeletedAt != nil || version.OwnerID != source.OwnerID || version.LibraryID == nil || source.LibraryID == nil || *version.LibraryID != *source.LibraryID {
				continue
			}
			if version.BackupChecksum == nil || version.BackupMetadata == nil || version.OriginalPath != source.OriginalPath {
				return errors.New("Invalid backup reference during refresh")
			}
			restored, e := domain.RestoreBackupImage(content, version.BackupMetadata)
			if e == nil {
				sum := sha1.Sum(restored)
				if !bytes.Equal(sum[:], version.BackupChecksum) {
					return errors.New("Backup reference checksum mismatch during refresh")
				}
				proved = append(proved, version)
				continue
			}
			if e.Error() != "Backup recovery source image changed" {
				return e
			}
			imageChanged = true
			var pin *ports.WorkerIphoneReferenceSnapshotRecord
			if version.ContentChecksum != nil {
				pin, e = tx.SourceRefreshSnapshot(ctx, source.ID, version.ContentChecksum)
				if e != nil {
					return e
				}
			}
			if pin == nil {
				invalid = append(invalid, version)
				invalidCount++
				continue
			}
			previous, e := s.files.ReadWorkerIphoneReferenceSnapshot(ctx, root, pin.Path, hex.EncodeToString(pin.Checksum))
			if e != nil {
				return e
			}
			restored, e = domain.RestoreBackupImage(previous, version.BackupMetadata)
			if e != nil {
				return e
			}
			sum := sha1.Sum(restored)
			if !bytes.Equal(sum[:], version.BackupChecksum) {
				return errors.New("Pinned snapshot cannot recover backup reference")
			}
			retained = append(retained, version)
		}
		checksum, e := hex.DecodeString(image.Checksum)
		if e != nil {
			return e
		}
		existing, e := tx.SourceRefreshSnapshot(ctx, source.ID, checksum)
		if e != nil {
			return e
		}
		if existing != nil && existing.Path != snapshot.Path {
			return errors.New("Conflicting immutable source snapshot")
		}
		if existing == nil {
			if e = tx.InsertSourceRefreshSnapshot(ctx, ports.WorkerIphoneReferenceSnapshotRecord{SourceID: source.ID, Checksum: checksum, Path: snapshot.Path, Signature: snapshot.Signature}); e != nil {
				return e
			}
		}
		sourceChanged := source.ContentChecksum == nil || !bytes.Equal(source.ContentChecksum, checksum)
		refsChanged := false
		for _, version := range proved {
			refsChanged = refsChanged || version.IsOffline || version.ContentChecksum == nil || !bytes.Equal(version.ContentChecksum, checksum)
		}
		for _, version := range retained {
			refsChanged = refsChanged || version.IsOffline
		}
		invalidOnline := false
		for _, version := range invalid {
			invalidOnline = invalidOnline || !version.IsOffline
		}
		signature, e = s.files.WorkerIphoneSourceSignature(ctx, source.OriginalPath)
		if e != nil {
			return e
		}
		if signature != image.Signature {
			return errors.New("Backup source changed before refresh commit")
		}
		status := "unchanged"
		if sourceChanged || refsChanged || invalidOnline {
			status = "refreshed"
		}
		if imageChanged {
			status = "image_changed"
		}
		result = ports.WorkerIphoneSourceRefreshResult{SourceID: id, Status: status, Checksum: image.Checksum, Signature: image.Signature, RestoredReferences: len(proved), RetainedReferences: len(retained), InvalidReferences: invalidCount, ImageFingerprint: image.Image, RecoveredAssetID: recovered}
		if !sourceChanged && !refsChanged && !invalidOnline {
			return nil
		}
		provedIDs := make([]string, len(proved))
		for i, version := range proved {
			provedIDs[i] = version.ID
		}
		if e = tx.PublishSourceRefreshChecksum(ctx, source.ID, checksum, provedIDs); e != nil {
			return e
		}
		for _, version := range proved {
			if e = tx.PublishSourceRefreshProved(ctx, version.ID, source.ID, source.OriginalPath, checksum); e != nil {
				return e
			}
		}
		for _, version := range invalid {
			if e = tx.SetSourceRefreshOffline(ctx, version.ID, source.ID, true); e != nil {
				return e
			}
		}
		for _, version := range retained {
			if e = tx.SetSourceRefreshOffline(ctx, version.ID, source.ID, false); e != nil {
				return e
			}
		}
		if len(retained) > 0 {
			ids := make([]string, len(retained))
			expected := map[string][]byte{}
			for i, version := range retained {
				ids[i] = version.ID
				expected[version.ID] = version.ContentChecksum
			}
			rows, e := tx.RecheckSourceRefreshRetained(ctx, ids)
			if e != nil {
				return e
			}
			for _, row := range rows {
				if row.IsOffline || row.ContentChecksum == nil || !bytes.Equal(row.ContentChecksum, expected[row.ID]) {
					return errors.New("Pinned immutable reference was invalidated")
				}
			}
		}
		signature, e = s.files.WorkerIphoneSourceSignature(ctx, source.OriginalPath)
		if e != nil {
			return e
		}
		if signature != image.Signature {
			return errors.New("Backup source changed before refresh commit")
		}
		return nil
	})
	if err != nil {
		var uncertain *ports.WorkerIphoneSourceCommitUncertain
		if createdPath != "" && !errors.As(err, &uncertain) {
			if cleanup := s.files.UnlinkWorkerIphoneSourceVersion(context.WithoutCancel(ctx), createdPath); cleanup != nil {
				return ports.WorkerIphoneSourceRefreshResult{}, &workerIphoneSourceRollback{err, cleanup}
			}
		}
		return ports.WorkerIphoneSourceRefreshResult{}, err
	}
	return result, nil
}

// preserveSourceUpload 在已锁定源事务中恢复最初上传；只清本次创建文件，不删除源、旧版本或pin。
func (s *WorkerIphoneSourceRefresh) preserveSourceUpload(ctx context.Context, tx ports.WorkerIphoneSourceRefreshTx, source ports.WorkerIphoneReferenceServiceAsset, checksum, root string) (id, path string, err error) {
	origin, err := tx.SourceRefreshUpload(ctx, source.ID)
	if err != nil || origin == nil {
		return "", "", err
	}
	if origin.RecoveredAssetID != nil {
		return *origin.RecoveredAssetID, "", nil
	}
	if hex.EncodeToString(origin.Checksum) == checksum {
		return "", "", nil
	}
	cfg, err := s.config()
	if err != nil {
		return "", "", err
	}
	if cfg == nil || cfg.HistoricalRoot == "" || origin.OriginalPath != source.OriginalPath {
		return "", "", errors.New("Unsafe original upload recovery destination")
	}
	actual, err := s.files.RealWorkerIphoneReferencePath(ctx, cfg.HistoricalRoot)
	if err != nil {
		return "", "", err
	}
	if actual != cfg.HistoricalRoot {
		return "", "", errors.New("Unsafe original upload recovery destination")
	}
	saved, err := tx.SourceRefreshSnapshot(ctx, source.ID, origin.Checksum)
	if err != nil {
		return "", "", err
	}
	if saved == nil {
		if origin.Recovery != nil {
			return "", "", errors.New("Original upload snapshot is missing")
		}
		return "", "", nil
	}
	baseline, err := s.files.ReadWorkerIphoneReferenceSnapshot(ctx, root, saved.Path, hex.EncodeToString(origin.Checksum))
	if err != nil {
		return "", "", err
	}
	content := baseline
	if origin.Recovery != nil {
		content, err = domain.RestoreBackupImage(baseline, origin.Recovery)
		if err != nil {
			return "", "", err
		}
	}
	sum := sha1.Sum(content)
	if !bytes.Equal(sum[:], origin.Checksum) {
		return "", "", errors.New("Original upload recovery checksum mismatch")
	}
	id, path, err = s.files.CreateWorkerIphoneSourceVersion(ctx, cfg.HistoricalRoot, content)
	if err != nil {
		return "", "", err
	}
	if source.LibraryID == nil {
		err = errors.New("Backup source ownership or availability changed")
	} else {
		err = tx.CreateSourceRefreshRecoveredAsset(ctx, ports.WorkerIphoneSourceRecoveredAsset{ID: id, OwnerID: source.OwnerID, LibraryID: *source.LibraryID, Path: path, Checksum: origin.Checksum, Snapshot: origin.Snapshot})
		if err == nil {
			err = tx.MarkSourceRefreshRecovered(ctx, source.ID, id)
		}
	}
	if err != nil {
		if cleanup := s.files.UnlinkWorkerIphoneSourceVersion(context.WithoutCancel(ctx), path); cleanup != nil {
			return "", "", cleanup
		}
		return "", "", err
	}
	return id, path, nil
}
