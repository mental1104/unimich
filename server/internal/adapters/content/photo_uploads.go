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
	if s.photoOnly {
		return input.Type == "IMAGE", nil
	}
	return s.Ready(ctx)
}

// preparePhoto 为 input 准备独立不可变版本，ctx 控制读取和锁等待。
// 返回 binding 和必调释放函数；视频返回空绑定。历史照片只读核对，旧文件和引用不搬迁或删除。
func (s *Uploads) preparePhoto(ctx context.Context, input domain.StagedMedia) (*domain.ContentBinding, func() error, error) {
	if input.Type != "IMAGE" {
		return nil, func() error { return nil }, nil
	}
	generation, err := s.catalog.PhotoInventoryGeneration(ctx)
	if err != nil {
		return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Photo inventory requires verification; retry later"}
	}
	evidence, _, err := s.files.Inspect(ctx, input.Path)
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
	current, err := s.catalog.PhotoInventoryGeneration(ctx)
	if err != nil || current != generation {
		return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Photo inventory changed; retry later"}
	}
	object, err := lease.Find(ctx)
	if err != nil {
		return nil, nil, err
	}
	if object == nil {
		candidates, cause := s.catalog.PhotoCandidates(ctx, evidence)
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
			// 只验证命中源；签名变化或无法恢复均阻断本次请求，不靠旧索引认定相同。
			if record.Failure != "" || record.Signature != candidate.Signature || record.Evidence.Kind != evidence.Kind || record.Evidence.Format != evidence.Format || record.Evidence.Fingerprint != evidence.Fingerprint || !bytes.Equal(record.Evidence.FileSHA256, candidate.Evidence.FileSHA256) {
				return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Photo source changed; retry after verification"}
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
	return &domain.ContentBinding{PhotoOnly: true, Generation: generation, Object: *object, Evidence: evidence}, lease.Close, nil
}
