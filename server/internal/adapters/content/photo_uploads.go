package content

import (
	"bytes"
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
)

// NewPhotoUploads 只临时开放有效照片范围；借用 catalog/files，不封存全库、不回收历史原片。
// 视频保留既有备份目标和上传事务，持有证明保持关闭。
func NewPhotoUploads(catalog *postgres.ContentCatalog, files *storage.ContentFiles) *Uploads {
	return &Uploads{catalog: catalog, files: files, photoOnly: true}
}

// ReadyFor 在 ctx 下选择 input 的上传路径；照片始终进入严格核验，覆盖失败不能偷偷退回旧路径。
// 非临时模式沿用原封存门槛；input.Type 由服务端暂存阶段判定，不读取客户端自定义开关。
func (s *Uploads) ReadyFor(ctx context.Context, input domain.StagedMedia) (bool, error) {
	if s.photoOnly || s.mediaScoped {
		return s.mediaAllowed(input.Type), nil
	}
	return s.Ready(ctx)
}

// prepareMedia 为 input 准备独立不可变版本，ctx 控制读取和锁等待。
// 返回 binding 和必调释放函数；关闭的类型返回空绑定。旧文件和引用不搬迁或删除。
func (s *Uploads) prepareMedia(ctx context.Context, input domain.StagedMedia) (*domain.ContentBinding, func() error, error) {
	if !s.mediaAllowed(input.Type) {
		return nil, func() error { return nil }, nil
	}
	// 完整照片独立建立已校验版本。历史覆盖只限制免传，不能阻塞无关的新文件。
	var generation int64
	var err error
	requireCoverage := input.Type != "IMAGE" || !input.Multipart
	if requireCoverage {
		generation, err = s.catalog.MediaInventoryGeneration(ctx, input.Type)
		if err != nil {
			return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Media inventory requires verification; retry later"}
		}
	}
	evidence, err := s.uploadEvidence(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	if evidence.Size != input.Size || !bytes.Equal(evidence.FileSHA1, input.Hash) {
		return nil, nil, errors.New("Upload content changed")
	}
	evidence, err = s.catalog.PinEvidence(ctx, evidence)
	if err != nil {
		return nil, nil, err
	}
	lease, err := s.catalog.Lock(ctx, evidence)
	if err != nil {
		return nil, nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = lease.Close()
		}
	}()
	if requireCoverage {
		_, err = s.catalog.MediaInventoryGeneration(ctx, input.Type)
		if err != nil {
			return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Media inventory changed; retry later"}
		}
	}
	object, err := lease.Find(ctx)
	reused := object != nil
	if err != nil {
		return nil, nil, err
	}
	if object == nil {
		candidates, cause := s.catalog.MediaCandidates(ctx, input.Type, evidence)
		if cause != nil {
			return nil, nil, cause
		}
		if len(candidates) > 0 {
			candidate := candidates[0]
			source, cause := s.catalog.LegacySource(ctx, candidate)
			if cause != nil {
				return nil, nil, cause
			}
			record, cause := s.files.InspectInventory(ctx, source)
			if cause != nil {
				return nil, nil, cause
			}
			if cause == nil && record.Failure == "" {
				record.Evidence, cause = s.catalog.PinEvidence(ctx, record.Evidence)
			}
			if cause != nil {
				return nil, nil, cause
			}
			// 只验证命中源；完整摘要变化或无法恢复均阻断本次请求，不靠旧索引认定相同。
			if record.Failure != "" || record.Evidence.Kind != evidence.Kind || record.Evidence.Format != evidence.Format || record.Evidence.Fingerprint != evidence.Fingerprint || !record.Evidence.MatchesFile(candidate.Evidence) {
				return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Media source changed; retry after verification"}
			}
		}
		// 临时能力从本次已验证上传复制代表文件；历史原片全部保留，不引入跨用户脆弱路径。
		path, cause := s.files.Publish(ctx, input.Path, evidence)
		if cause != nil {
			return nil, nil, cause
		}
		object, err = lease.Publish(ctx, path, evidence)
		if err != nil {
			return nil, nil, err
		}
	}
	stream, err := s.files.OpenVersion(ctx, *object, evidence)
	if err != nil {
		return nil, nil, err
	}
	if err = stream.Close(); err != nil {
		return nil, nil, err
	}
	keep = true
	return &domain.ContentBinding{Reused: reused, MediaType: input.Type, PhotoOnly: input.Type == "IMAGE", Generation: generation, Object: *object, Evidence: evidence}, lease.Close, nil
}

// NewMediaUploads 按图片、视频独立选择同步门禁；关闭的一类保留原上传路径。
func NewMediaUploads(catalog *postgres.ContentCatalog, files *storage.ContentFiles, photos, videos bool) *Uploads {
	return &Uploads{catalog: catalog, files: files, mediaScoped: true, photos: photos, videos: videos}
}

func (s *Uploads) mediaAllowed(kind string) bool {
	if s.photoOnly {
		return kind == "IMAGE"
	}
	return kind == "IMAGE" && s.photos || kind == "VIDEO" && s.videos
}
