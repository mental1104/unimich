package postgres

import (
	"bytes"
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// commitMediaContent 在调用者的 q 事务内同时建立新资产及可选旧受管资产引用；任何失败回滚整次资产创建。
// id 是本次已创建的逻辑资产；input.Content 仅接受服务端实际验证的内部证据，不读取 HTTP 字段。
func commitMediaContent(ctx context.Context, q *sqlcgen.Queries, id string, input domain.MediaCreate) error {
	binding := input.Content
	if binding == nil {
		return nil
	}
	var generation int64
	var err error
	mediaType := binding.MediaType
	if mediaType == "" && binding.PhotoOnly {
		mediaType = "IMAGE"
	}
	if mediaType != "" {
		if (mediaType != "IMAGE" && mediaType != "VIDEO") || input.File.Type != mediaType || binding.Legacy != nil {
			return errors.New("Invalid media content binding")
		}
		generation, err = q.LockPhotoInventoryGeneration(ctx)
	} else {
		generation, err = q.LockContentInventoryGeneration(ctx)
	}
	if err != nil {
		return err
	}
	// 保留目录锁和不可变版本提交原子性，免传仍在锁内检查覆盖。
	if mediaType == "" && generation != binding.Generation {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content inventory changed; retry later"}
	}
	if input.LibraryID != nil || binding.Evidence.Size != input.File.Size || !bytes.Equal(binding.Evidence.FileSHA1, input.File.Hash) {
		return errors.New("Invalid uploaded content binding")
	}
	if _, err := q.LockReadyContent(ctx, binding.Object.ID); err != nil {
		return err
	}
	if _, err := q.InsertContentVersion(ctx, sqlcgen.InsertContentVersionParams{AssetId: id, ContentId: binding.Object.ID, Revision: 1, FileSHA1: binding.Evidence.FileSHA1, FileSHA256: binding.Evidence.FileSHA256, FileSize: binding.Evidence.Size, Recovery: binding.Evidence.Recovery}); err != nil {
		return err
	}
	if mediaType != "" && !(mediaType == "IMAGE" && input.File.Multipart) {
		pending, cause := q.MediaInventoryPendingCount(ctx, sqlcgen.MediaInventoryPendingCountParams{FingerprintVersion: domain.ContentFingerprintVersion, MediaType: mediaType})
		if cause != nil {
			return cause
		}
		if pending != 0 {
			return &domain.Fault{Kind: domain.Unavailable, Message: "Media inventory requires verification; retry later"}
		}
	}
	if legacy := binding.Legacy; legacy != nil {
		if !legacy.Managed {
			return errors.New("Invalid legacy migration")
		}
		if _, err := q.LockContentAsset(ctx, sqlcgen.LockContentAssetParams{ID: legacy.Source.ID, OwnerId: legacy.Source.UserID}); err != nil {
			return err
		}
		row, err := q.AssetDetail(ctx, legacy.Source.ID)
		if err != nil {
			return err
		}
		if row.LibraryId != nil || row.OriginalPath != legacy.Source.Path || !bytes.Equal(row.Checksum, legacy.Evidence.FileSHA1) {
			return errors.New("Legacy asset changed")
		}
		if _, err = q.InsertContentVersion(ctx, sqlcgen.InsertContentVersionParams{AssetId: legacy.Source.ID, ContentId: binding.Object.ID, Revision: 1, FileSHA1: legacy.Evidence.FileSHA1, FileSHA256: legacy.Evidence.FileSHA256, FileSize: legacy.Evidence.Size, Recovery: legacy.Evidence.Recovery}); err != nil {
			return err
		}
	}
	return nil
}
