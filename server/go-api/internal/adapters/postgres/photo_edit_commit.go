package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"time"
)

// CreatePhotoEditMedia 在ctx下把ownerID/versionID固定为本次input的hidden资产身份，尚不计费或入栈。
func (s *MediaStore) CreatePhotoEditMedia(ctx context.Context, ownerID, versionID string, input domain.MediaCreate) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	e = q.CreatePhotoEditMedia(ctx, sqlcgen.CreatePhotoEditMediaParams{ID: versionID, OwnerId: ownerID, OriginalPath: input.File.Path, FileCreatedAt: input.CreatedAt, FileModifiedAt: input.ModifiedAt, Checksum: input.File.Hash, OriginalFileName: input.File.Name})
	if e != nil {
		var pg *pgconn.PgError
		if errors.As(e, &pg) && pg.Code == "23505" && pg.ConstraintName == "UQ_assets_owner_checksum" {
			return ports.ErrMediaDuplicate
		}
		return e
	}
	if e = q.EnsurePhotoEditExif(ctx, sqlcgen.EnsurePhotoEditExifParams{AssetId: versionID, FileSizeInByte: &input.File.Size}); e != nil {
		return e
	}
	if e = q.CreateMediaTask(ctx, versionID); e != nil {
		return e
	}
	if e = commitMediaContent(ctx, q, versionID, input); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// EnsurePhotoEditExif 在ctx下为已授权id补size；覆盖仅限原文件大小，保留其他EXIF字段。
func (s *MediaStore) EnsurePhotoEditExif(ctx context.Context, id string, size int64) error {
	return s.q.EnsurePhotoEditExif(ctx, sqlcgen.EnsurePhotoEditExifParams{AssetId: id, FileSizeInByte: &size})
}

// AddPhotoEditUsage 在ctx下执行ownerID的新资产bytes计费；既有资产恢复不重复收费。
func (s *MediaStore) AddPhotoEditUsage(ctx context.Context, ownerID string, bytes int64) error {
	return s.q.AddMediaUsage(ctx, sqlcgen.AddMediaUsageParams{ID: ownerID, QuotaUsageInBytes: bytes})
}

// RollbackPhotoEditMedia 在ctx下仅撤销ownerID/id/path三者均匹配的新行，物理文件交原worker回收。
func (s *MediaStore) RollbackPhotoEditMedia(ctx context.Context, ownerID, id, path string) error {
	return s.q.RollbackPhotoEditMedia(ctx, sqlcgen.RollbackPhotoEditMediaParams{ID: id, OwnerId: ownerID, OriginalPath: path})
}

// AppendPhotoEditStack 在ctx下持原按用户raw-pair事务锁，将editedID追加到originalID的当前组。
// 保留已有主图/成员；只有新hidden资产加入成功才跟随原片可见性，返回真实组ID和是否变更。
func (s *MediaStore) AppendPhotoEditStack(ctx context.Context, ownerID, originalID, editedID string) (string, bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return "", false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if e = q.LockPhotoEditStackOwner(ctx, ownerID); e != nil {
		return "", false, e
	}
	assets, e := q.LockPhotoEditStackAssets(ctx, sqlcgen.LockPhotoEditStackAssetsParams{OwnerID: ownerID, Ids: []string{originalID, editedID}})
	if e != nil {
		return "", false, e
	}
	var original, edited *sqlcgen.LockPhotoEditStackAssetsRow
	for n := range assets {
		if assets[n].ID == originalID {
			original = &assets[n]
		}
		if assets[n].ID == editedID {
			edited = &assets[n]
		}
	}
	if original == nil || edited == nil || originalID == editedID || (original.Visibility != "timeline" && original.Visibility != "archive") {
		return "", false, &domain.Fault{Kind: domain.Missing, Message: "Original or edited photo is unavailable"}
	}
	if edited.StackId != nil && (original.StackId == nil || *edited.StackId != *original.StackId) {
		return "", false, &domain.Fault{Kind: domain.Conflict, Message: "The edited photo belongs to another stack"}
	}
	var stackID string
	changed := true
	ids := []string{editedID}
	if original.StackId != nil {
		stackID, e = q.LockPhotoEditStack(ctx, sqlcgen.LockPhotoEditStackParams{ID: *original.StackId, OwnerId: ownerID})
		if errors.Is(e, pgx.ErrNoRows) {
			return "", false, &domain.Fault{Kind: domain.Conflict, Message: "The original stack changed. Retry the commit."}
		}
		if e != nil {
			return "", false, e
		}
		if edited.StackId != nil && *edited.StackId == stackID {
			changed = false
		}
	} else {
		stackID, e = q.CreateStack(ctx, sqlcgen.CreateStackParams{OwnerId: ownerID, PrimaryAssetId: originalID})
		if e != nil {
			return "", false, e
		}
		ids = append(ids, originalID)
	}
	if changed {
		if e = q.AssignPhotoEditStack(ctx, sqlcgen.AssignPhotoEditStackParams{StackID: &stackID, Visibility: original.Visibility, UpdatedAt: time.Now().Truncate(time.Millisecond), Ids: ids}); e != nil {
			return "", false, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return "", false, e
	}
	return stackID, changed, nil
}

var _ ports.PhotoEditCommitStore = (*MediaStore)(nil)
