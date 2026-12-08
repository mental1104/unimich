package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"time"
)

// BackupUploadTarget 在ctx下读取配置库；缺失返回原400，非所有者返回nil且不会取得写入根权限。
func (s *MediaStore) BackupUploadTarget(ctx context.Context, userID string) (*domain.BackupUploadTarget, error) {
	library, err := s.backup.Library()
	if err != nil || library == nil {
		return nil, err
	}
	row, err := s.q.LibraryByID(ctx, *library)
	if errors.Is(databaseError(err), ports.ErrNotFound) {
		return nil, &domain.Fault{Kind: domain.Invalid, Message: "Configured iPhone backup library is unavailable"}
	}
	if err != nil {
		return nil, err
	}
	if row.OwnerId != userID {
		return nil, nil
	}
	zone := s.backup.Zone
	if zone == "" {
		zone = "Asia/Shanghai"
	}
	return &domain.BackupUploadTarget{LibraryID: *library, Root: s.backup.Root, HistoricalRoot: s.backup.HistoricalRoot, TimeZone: zone, MinMonth: s.backup.MinMonth, SnapshotRoot: s.backup.SnapshotRoot, ImportPaths: row.ImportPaths, ExclusionPatterns: row.ExclusionPatterns}, nil
}

// WithBackupUploadLock 在独立锁池持有原会话851锁执行action；业务SQL继续使用业务池。
// ctx取消后仍限时释放，连接不返回带锁池；等锁请求只占锁池队列，不占业务连接。
func (s *MediaStore) WithBackupUploadLock(ctx context.Context, action func() error) error {
	conn, err := s.backupLocks.Acquire(ctx)
	if err != nil {
		return err
	}
	queries := sqlcgen.New(conn)
	if err = queries.AcquireBackupUploadLock(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Conn().Close(cleanup)
		conn.Release()
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if queries.ReleaseBackupUploadLock(cleanup) != nil {
			_ = conn.Conn().Close(cleanup)
		}
		conn.Release()
	}()
	return action()
}

// BackupPathReserved 在ctx下保护目标库路径指纹，不过滤仍占唯一键的离线/软删记录。
func (s *MediaStore) BackupPathReserved(ctx context.Context, userID, libraryID string, hash []byte) (bool, error) {
	return s.q.BackupPathReserved(ctx, sqlcgen.BackupPathReservedParams{OwnerId: userID, LibraryId: &libraryID, Checksum: hash})
}

// CaptureBackupUpload 在ctx下锁定id，核对owner/input归属及完整内容后写原可信来源、快照表；失败整体回滚。
func (s *MediaStore) CaptureBackupUpload(ctx context.Context, userID, id string, input domain.MediaCreate, capture domain.BackupUploadCapture) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	asset, err := q.LockBackupUploadAsset(ctx, id)
	if err != nil {
		return err
	}
	if input.LibraryID == nil || asset.OwnerId != userID || asset.LibraryId == nil || *asset.LibraryId != *input.LibraryID || !asset.IsExternal || asset.BackupChecksum != nil || asset.DeletedAt != nil || asset.IsOffline || asset.OriginalPath != input.File.Path || !bytes.Equal(asset.ContentChecksum, input.File.Hash) {
		return errors.New("Upload origin asset changed")
	}
	library, err := q.LibraryByID(ctx, *input.LibraryID)
	if err != nil || library.OwnerId != userID {
		return errors.New("Upload source ownership changed")
	}
	if capture.SnapshotPath != "" {
		if err = q.CaptureBackupUploadSnapshot(ctx, sqlcgen.CaptureBackupUploadSnapshotParams{SourceId: id, Checksum: input.File.Hash, Path: capture.SnapshotPath, Signature: capture.SnapshotSignature}); err != nil {
			return err
		}
	}
	// 所有值取实际新资产，与原Date.toISOString保留同样毫秒UTC及null字段。
	snapshot, err := json.Marshal(struct {
		OriginalFileName string  `json:"originalFileName"`
		FileCreatedAt    string  `json:"fileCreatedAt"`
		FileModifiedAt   string  `json:"fileModifiedAt"`
		LocalDateTime    string  `json:"localDateTime"`
		Type             string  `json:"type"`
		IsFavorite       bool    `json:"isFavorite"`
		Visibility       string  `json:"visibility"`
		LivePhotoVideoID *string `json:"livePhotoVideoId"`
		Duration         *int32  `json:"duration"`
	}{asset.OriginalFileName, asset.FileCreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"), asset.FileModifiedAt.UTC().Format("2006-01-02T15:04:05.000Z"), asset.LocalDateTime.UTC().Format("2006-01-02T15:04:05.000Z"), asset.Type, asset.IsFavorite, string(asset.Visibility), asset.LivePhotoVideoId, asset.Duration})
	if err != nil {
		return err
	}
	if err = q.CaptureBackupUploadOrigin(ctx, sqlcgen.CaptureBackupUploadOriginParams{AssetId: id, OriginalPath: input.File.Path, Checksum: input.File.Hash, Recovery: capture.Recovery, Snapshot: snapshot}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RemoveFailedBackupUpload 在ctx下仅删除本次新建外部id的owner记录，相关证据由原FK级联回收。
func (s *MediaStore) RemoveFailedBackupUpload(ctx context.Context, userID, id string) error {
	return s.q.RemoveFailedBackupUpload(ctx, sqlcgen.RemoveFailedBackupUploadParams{ID: id, OwnerId: userID})
}
