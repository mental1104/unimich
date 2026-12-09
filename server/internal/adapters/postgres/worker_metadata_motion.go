package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// FindWorkerMetadataLive 在ctx下保留原反类型CID匹配和无行nil，不额外过滤可见性或软删。
func (s *IdentityStore) FindWorkerMetadataLive(ctx context.Context, asset ports.WorkerMetadataAsset, cid string) (*ports.WorkerMetadataMotionAsset, error) {
	kind := "VIDEO"
	if asset.Type == "VIDEO" {
		kind = "IMAGE"
	}
	row, e := s.queries.FindWorkerMetadataLive(ctx, sqlcgen.FindWorkerMetadataLiveParams{ID: asset.ID, OwnerID: asset.OwnerID, LibraryID: asset.LibraryID, Type: kind, Cid: cid})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, workerStoreFailure(e)
	}
	return &ports.WorkerMetadataMotionAsset{ID: row.ID, OwnerID: row.OwnerId, OriginalPath: row.OriginalPath, Visibility: row.Visibility}, nil
}

// FindWorkerMetadataMotion 在ctx下按owner/library/原字节checksum查重，不跨用户合并文件。
func (s *IdentityStore) FindWorkerMetadataMotion(ctx context.Context, owner string, library *string, checksum []byte) (*ports.WorkerMetadataMotionAsset, error) {
	row, e := s.queries.FindWorkerMetadataMotion(ctx, sqlcgen.FindWorkerMetadataMotionParams{OwnerID: owner, LibraryID: library, Checksum: checksum})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, workerStoreFailure(e)
	}
	return &ports.WorkerMetadataMotionAsset{ID: row.ID, OwnerID: row.OwnerId, OriginalPath: row.OriginalPath, Visibility: row.Visibility}, nil
}

// WorkerMetadataMotionByID 在ctx下只读旧动图原路径，缺失不授权磁盘删除。
func (s *IdentityStore) WorkerMetadataMotionByID(ctx context.Context, id string) (*ports.WorkerMetadataMotionAsset, error) {
	row, e := s.queries.WorkerMetadataMotionByID(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, workerStoreFailure(e)
	}
	return &ports.WorkerMetadataMotionAsset{ID: row.ID, OwnerID: row.OwnerId, OriginalPath: row.OriginalPath, Visibility: row.Visibility}, nil
}

// CreateWorkerMetadataMotion 在ctx下独立提交隐藏VIDEO；仅原两个checksum键冲突转换为可复查信号。
func (s *IdentityStore) CreateWorkerMetadataMotion(ctx context.Context, input ports.WorkerMetadataMotionCreate) (ports.WorkerMetadataMotionAsset, error) {
	row, e := s.queries.CreateWorkerMetadataMotion(ctx, sqlcgen.CreateWorkerMetadataMotionParams{ID: input.ID, OwnerID: input.OwnerID, LibraryID: input.LibraryID, Path: input.OriginalPath, Filename: input.OriginalFileName, OriginalDate: input.Dates.DateTimeOriginal, Modified: input.ModifiedAt, LocalDate: input.Dates.LocalDateTime, Checksum: input.Checksum})
	var pg *pgconn.PgError
	if errors.As(e, &pg) && (pg.ConstraintName == "UQ_assets_owner_checksum" || pg.ConstraintName == "asset_ownerId_libraryId_checksum_idx") {
		return ports.WorkerMetadataMotionAsset{}, ports.ErrWorkerMetadataChecksumConflict
	}
	return ports.WorkerMetadataMotionAsset{ID: row.ID, OwnerID: row.OwnerId, OriginalPath: row.OriginalPath, Visibility: row.Visibility}, workerStoreFailure(e)
}

// AddWorkerMetadataMotionUsage 在ctx下只增加未删除用户实际视频字节用量，失败保留此前已建motion行。
func (s *IdentityStore) AddWorkerMetadataMotionUsage(ctx context.Context, id string, size int64, now time.Time) error {
	return workerStoreFailure(s.queries.AddWorkerMetadataMotionUsage(ctx, sqlcgen.AddWorkerMetadataMotionUsageParams{ID: id, Size: size, Now: now}))
}

// HideWorkerMetadataMotion 在ctx下独立更新可见性，原审计/同步触发器保持运行。
func (s *IdentityStore) HideWorkerMetadataMotion(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.HideWorkerMetadataMotion(ctx, id))
}

// LinkWorkerMetadataMotion 在ctx下只修改照片的livePhotoVideoId，不转移任何文件归属。
func (s *IdentityStore) LinkWorkerMetadataMotion(ctx context.Context, id, motion string) error {
	return workerStoreFailure(s.queries.LinkWorkerMetadataMotion(ctx, sqlcgen.LinkWorkerMetadataMotionParams{ID: id, MotionID: motion}))
}

// RemoveWorkerMetadataMotionAlbums 在ctx下删除隐藏motion的全部相册关联，不删除相册本身或其他媒体。
func (s *IdentityStore) RemoveWorkerMetadataMotionAlbums(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.RemoveWorkerMetadataMotionAlbums(ctx, id))
}

// QueueWorkerMetadataEncodeTask 在ctx下沿原普通任务规则递增代次，保留旧attempts。
func (s *IdentityStore) QueueWorkerMetadataEncodeTask(ctx context.Context, id string, now time.Time) error {
	return workerStoreFailure(s.queries.QueueWorkerMetadataEncodeTask(ctx, sqlcgen.QueueWorkerMetadataEncodeTaskParams{ID: id, Now: now}))
}

// FailWorkerMetadataEncodeTask 在ctx下保留已建motion/文件并标失败，错误文字按原UTF16上限截断。
func (s *IdentityStore) FailWorkerMetadataEncodeTask(ctx context.Context, id string, cause error, now time.Time) error {
	message := workerTaskErrorText(cause)
	return workerStoreFailure(s.queries.FailWorkerMetadataEncodeTask(ctx, sqlcgen.FailWorkerMetadataEncodeTaskParams{ID: id, Now: now, Message: message}))
}
