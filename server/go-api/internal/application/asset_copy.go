package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"time"
)

// AssetCopy 保留原分阶段复制顺序与非原子错误边界，不将元数据复制变成原片迁移。
type AssetCopy struct {
	store ports.AssetCopyStore
	files ports.AssetCopyFiles
	jobs  ports.AssetCopyJobs
}

// NewAssetCopy 借用 store/files/jobs，不额外创建数据库、文件根或队列生命周期。
func NewAssetCopy(store ports.AssetCopyStore, files ports.AssetCopyFiles, jobs ports.AssetCopyJobs) *AssetCopy {
	return &AssetCopy{store: store, files: files, jobs: jobs}
}

// Copy 在 ctx 下先检查 actor 对 request 两资源的原 owner/PIN 权限，再按相册/分享/堆叠/收藏/旁车顺序提交。
func (s *AssetCopy) Copy(ctx context.Context, actor domain.Actor, request domain.AssetCopyRequest) error {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	allowed, e := s.store.MutableAssetIDs(ctx, actor.User.ID, []string{request.SourceID, request.TargetID}, elevated)
	if e != nil {
		return e
	}
	set := stringSet(allowed)
	if !set[request.SourceID] || !set[request.TargetID] {
		return fault(domain.Invalid, "Not found or no asset.copy access")
	}
	source, e := s.store.AssetCopyState(ctx, request.SourceID)
	if e != nil {
		if errors.Is(e, ports.ErrNotFound) {
			return fault(domain.Invalid, "Both assets must exist")
		}
		return e
	}
	target, e := s.store.AssetCopyState(ctx, request.TargetID)
	if e != nil {
		if errors.Is(e, ports.ErrNotFound) {
			return fault(domain.Invalid, "Both assets must exist")
		}
		return e
	}
	if request.SourceID == request.TargetID {
		return fault(domain.Invalid, "Source and target id must be distinct")
	}
	if request.Albums {
		if e = s.store.CopyAssetAlbums(ctx, source.ID, target.ID); e != nil {
			return e
		}
	}
	if request.SharedLinks {
		if e = s.store.CopyAssetShares(ctx, source.ID, target.ID); e != nil {
			return e
		}
	}
	if request.Stack && source.StackID != nil {
		if target.StackID != nil {
			if e = s.store.MergeCopiedStack(ctx, *source.StackID, *target.StackID); e != nil {
				return e
			}
			if e = s.store.DeleteCopiedStack(ctx, *source.StackID); e != nil {
				return e
			}
		} else if e = s.store.AssignCopiedStack(ctx, target.ID, *source.StackID); e != nil {
			return e
		}
	}
	if request.Favorite {
		if e = s.store.CopyAssetFavorite(ctx, target.ID, source.Favorite); e != nil {
			return e
		}
	}
	if request.Sidecar && source.SidecarPath != nil && *source.SidecarPath != "" {
		path, e := s.files.CopyAssetSidecar(ctx, *source.SidecarPath, target.OriginalPath, target.SidecarPath)
		if e != nil {
			return e
		}
		if e = s.store.SaveCopiedSidecar(ctx, target.ID, path); e != nil {
			return e
		}
		return s.jobs.RefreshCopiedMetadata(ctx, target.ID, target.Type)
	}
	return nil
}
