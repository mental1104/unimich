package postgres

import (
	"context"
	"crypto/sha1"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// MediaStore 使用原 schema 保存上传事务，不向上层泄漏 pgx 或 sqlc 类型。
type MediaStore struct {
	AlbumCounts     ports.AlbumCountCache
	discovery       chan discoveryRequest
	Portraits       ports.PortraitLookup
	graph           graphRuntime
	exploreCache    exploreCache
	smartFilter     func([]byte) (domain.StructuredSearch, error)
	unifiedIndexed  bool
	speechIndexed   bool
	backup          config.IphoneBackup
	pool            *pgxpool.Pool
	backupLocks     *pgxpool.Pool
	ownsBackupLocks bool
	q               *sqlcgen.Queries
}

// NewMediaStore 使用ctx、业务pool及backup配置构建适配器，不执行DDL；调用者负责Close。
// 上传锁使用独立的单连接池，等待851锁的请求不能占满业务池并阻断持锁回调的SQL。
// 配置或连接池初始化失败时返回错误，不把不可用锁静默降级为无锁发布。
func NewMediaStore(ctx context.Context, pool *pgxpool.Pool, backup config.IphoneBackup) (*MediaStore, error) {
	lockConfig := pool.Config()
	lockConfig.MaxConns = 1
	lockConfig.MinConns = 0
	lockConfig.MinIdleConns = 0
	locks, err := pgxpool.NewWithConfig(ctx, lockConfig)
	if err != nil {
		return nil, err
	}
	return &MediaStore{backup: backup, pool: pool, q: sqlcgen.New(pool), backupLocks: locks, ownsBackupLocks: true}, nil
}

// NewWorkerMediaStore 为后台查询/恢复投影借用pool与backup，不创建HTTP上传专用锁池。
// worker发布使用既有专属仓库的851/852锁；本对象不拥有pool，Close不得关闭角色共享连接。
func NewWorkerMediaStore(pool *pgxpool.Pool, backup config.IphoneBackup) *MediaStore {
	return &MediaStore{backup: backup, pool: pool, q: sqlcgen.New(pool), backupLocks: pool}
}

// Close 关闭本适配器拥有的锁池；业务pool仍由装配层所有，不在这里关闭。
func (s *MediaStore) Close() {
	if s.ownsBackupLocks {
		s.backupLocks.Close()
	}
}

// UploadDuplicate 在 ctx 下查询 userID/hash，判重包括普通上传的已归档、锁定及回收站记录。
func (s *MediaStore) UploadDuplicate(ctx context.Context, userID string, hash []byte) (string, error) {
	library, err := s.backup.Library()
	if err != nil {
		return "", err
	}
	id, e := s.q.UploadDuplicate(ctx, sqlcgen.UploadDuplicateParams{OwnerID: userID, Checksum: hash, BackupLibrary: library})
	return id, databaseError(e)
}

// CreateMedia 在 ctx 下原子提交 userID 的 input 及任务账本；唯一键冲突回滚全部写入。
func (s *MediaStore) CreateMedia(ctx context.Context, userID string, input domain.MediaCreate) (string, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return "", e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	checksum := input.File.Hash
	var content []byte
	if input.LibraryID != nil {
		pathHash := sha1.Sum([]byte("path:" + input.File.Path))
		checksum = pathHash[:]
		content = input.File.Hash
	}
	id, e := q.CreateMedia(ctx, sqlcgen.CreateMediaParams{OwnerId: userID, Type: input.File.Type, OriginalPath: input.File.Path, FileCreatedAt: input.CreatedAt, FileModifiedAt: input.ModifiedAt, Checksum: checksum, OriginalFileName: input.File.Name, IsFavorite: input.Favorite, Visibility: sqlcgen.AssetVisibilityEnum(input.Visibility), Duration: input.Duration, MotionID: input.MotionID, LibraryID: input.LibraryID, ContentChecksum: content})
	if e != nil {
		var pg *pgconn.PgError
		if errors.As(e, &pg) && pg.Code == "23505" && pg.ConstraintName == "UQ_assets_owner_checksum" {
			return "", ports.ErrMediaDuplicate
		}
		return "", e
	}
	if e = q.CreateMediaExif(ctx, sqlcgen.CreateMediaExifParams{AssetId: id, FileSizeInByte: &input.File.Size}); e != nil {
		return "", e
	}
	if input.Sidecar != nil {
		if e = q.CreateMediaSidecar(ctx, sqlcgen.CreateMediaSidecarParams{AssetId: id, Path: input.Sidecar.Path}); e != nil {
			return "", e
		}
	}
	for _, item := range input.Metadata {
		if e = q.CreateMediaMetadata(ctx, sqlcgen.CreateMediaMetadataParams{AssetId: id, Key: item.Key, Value: item.Value}); e != nil {
			return "", e
		}
	}
	if ref, ok := resolveUpload(input); ok {
		if e = appendResolveVersion(ctx, tx, userID, id, ref); e != nil {
			return "", e
		}
	}
	if e = q.CreateMediaTask(ctx, id); e != nil {
		return "", e
	}
	if input.LibraryID == nil {
		if e = q.AddMediaUsage(ctx, sqlcgen.AddMediaUsageParams{ID: userID, QuotaUsageInBytes: input.File.Size}); e != nil {
			return "", e
		}
	}
	if e = commitMediaContent(ctx, q, id, input); e != nil {
		return "", e
	}
	if e = tx.Commit(ctx); e != nil {
		return "", e
	}
	return id, nil
}

// FailMediaDispatch 在 ctx 下仅修改 id 尚未开始的 queued 阶段，避免覆盖已运行任务。
func (s *MediaStore) FailMediaDispatch(ctx context.Context, id string) error {
	return s.q.FailMediaDispatch(ctx, id)
}

var _ ports.MediaStore = (*MediaStore)(nil)

// BackupUploadGate 在ctx下按原配置读取目标库所有权；全部开关允许时不额外读取库或验证配置。
func (s *MediaStore) BackupUploadGate(ctx context.Context, userID string) (domain.BackupUploadGate, error) {
	result := domain.BackupUploadGate{UploadsPaused: s.backup.UploadsPaused, VideosPaused: s.backup.VideosPaused}
	if !result.UploadsPaused && !result.VideosPaused {
		return result, nil
	}
	library, err := s.backup.Library()
	if err != nil || library == nil {
		return result, err
	}
	row, err := s.q.LibraryByID(ctx, *library)
	if errors.Is(databaseError(err), ports.ErrNotFound) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Owner = row.OwnerId == userID
	return result, nil
}

// AttachSharedUpload 在ctx下把id加入已认证link；个人分享去重，album沿用相簿插入/封面机制并返回实际成员。
func (s *MediaStore) AttachSharedUpload(ctx context.Context, link domain.SharedLink, id string) ([]string, error) {
	if link.AlbumID == nil {
		return nil, s.q.AttachUploadSharedAsset(ctx, sqlcgen.AttachUploadSharedAssetParams{SharedLinkId: link.ID, AssetId: id})
	}
	albums := NewAlbumStore(s.pool)
	view, err := albums.AlbumView(ctx, *link.AlbumID, link.UserID, false, false)
	if errors.Is(err, ports.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = albums.AddAlbumAssets(ctx, *link.AlbumID, []string{id}); err != nil {
		return nil, err
	}
	members := make([]string, 0, len(view.Members))
	for _, member := range view.Members {
		members = append(members, member.User.ID)
	}
	return members, nil
}
