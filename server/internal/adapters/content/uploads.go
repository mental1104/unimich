// Package content 将不可变文件和目录事务组合为同步上传门禁，不注册异步判重任务。
package content

import (
	"bytes"
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
)

// Uploads 借用全局目录和文件适配器；每次请求独立持有指纹锁直到资产事务结束。
type Uploads struct {
	catalog          *postgres.ContentCatalog
	files            *storage.ContentFiles
	deferUntilSealed bool
	photoOnly        bool
	mediaScoped      bool
	photos, videos   bool
}

// PossessionSource 在 ctx 下准备完整原文件候选，不返回来源身份；最终证明仍须验证完整摘要、大小和新鲜 HMAC。
func (s *Uploads) PossessionSource(ctx context.Context, digest []byte, size int64) (io.ReadCloser, error) {
	binding, err := s.catalog.PossessionVersion(ctx, digest, size)
	if err != nil {
		return nil, err
	}
	if binding != nil {
		return s.files.OpenVersion(ctx, binding.Object, binding.Evidence)
	}
	legacy, err := s.catalog.LegacyInventory(ctx)
	if err != nil {
		return nil, err
	}
	for _, candidate := range legacy {
		if bytes.Equal(candidate.Evidence.FileSHA256, digest) {
			source, cause := s.catalog.LegacySource(ctx, candidate)
			if cause != nil {
				return nil, cause
			}
			candidate.Source = source
			return s.files.OpenLegacyVersion(ctx, candidate)
		}
	}
	return nil, nil
}

// NewUploads 构造 catalog/files 的同步组合，不开启门禁或迁移数据库。
func NewUploads(catalog *postgres.ContentCatalog, files *storage.ContentFiles, deferUntilSealed ...bool) *Uploads {
	deferGate := len(deferUntilSealed) > 0 && deferUntilSealed[0]
	return &Uploads{catalog: catalog, files: files, deferUntilSealed: deferGate}
}

// Ready 仅在显式延迟启用模式下等待首次封存；封存后不因单个新异常而退回旧上传。
func (s *Uploads) Ready(ctx context.Context) (bool, error) {
	// 临时照片模式不开放无媒体类型的持有证明能力；普通照片上传走 ReadyFor。
	if s.photoOnly {
		return false, nil
	}
	if !s.deferUntilSealed {
		return true, nil
	}
	return s.catalog.InventorySealed(ctx)
}

// Prepare 在 ctx 下先确认全部旧文件仍与封存证据一致，再验证 input 并固定独立内容对象。
// 即使匹配其他用户也只返回内部 binding；完整文件恢复验证通过后才允许上传事务提交。
func (s *Uploads) Prepare(ctx context.Context, input domain.StagedMedia) (*domain.ContentBinding, func() error, error) {
	if s.photoOnly || s.mediaScoped {
		return s.prepareMedia(ctx, input)
	}
	ready, err := s.Ready(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !ready {
		return nil, func() error { return nil }, nil
	}
	generation, generationError := s.catalog.InventoryGeneration(ctx)
	if generationError != nil {
		return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Content inventory requires verification; retry later"}
	}
	legacy, err := s.catalog.LegacyInventory(ctx)
	if err == nil {
		for index, source := range legacy {
			if s.files.CheckLegacySignature(ctx, source) == nil {
				continue
			}
			// 封存后新进入或发生变化的旧资产由本次请求同步核验，不依赖后台任务补做去重。
			full, cause := s.catalog.LegacySource(ctx, source)
			if cause != nil {
				err = cause
				break
			}
			record, cause := s.files.InspectInventory(ctx, full)
			if cause != nil {
				err = cause
				break
			}
			stored, cause := s.catalog.RecordInventory(ctx, record)
			if cause != nil {
				err = cause
				break
			}
			if !stored || record.Failure != "" {
				err = errors.New("Legacy inventory verification failed")
				break
			}
			record.Evidence.Recovery = nil
			legacy[index].Evidence, legacy[index].Signature = record.Evidence, record.Signature
		}
	}
	if err != nil {
		return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Content inventory requires verification; retry later"}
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
	// 等待同指纹请求期间，旧资产可能已经迁入或新增；重新读取代数及旧目录，不能使用已回收的路径。
	currentGeneration, cause := s.catalog.InventoryGeneration(ctx)
	if cause != nil || currentGeneration != generation {
		return nil, nil, &domain.Fault{Kind: domain.Unavailable, Message: "Content inventory changed; retry later"}
	}
	legacy, err = s.catalog.LegacyInventory(ctx)
	if err != nil {
		return nil, nil, err
	}
	object, err := lease.Find(ctx)
	reused := object != nil
	if err != nil {
		return nil, nil, err
	}
	var retired *domain.LegacyContentEvidence
	for _, candidate := range legacy {
		if !candidate.Managed || candidate.Evidence.Kind != evidence.Kind || candidate.Evidence.Fingerprint != evidence.Fingerprint {
			continue
		}
		if cause := lease.LockTemplate(ctx); cause != nil {
			return nil, nil, cause
		}
		actual, signature, cause := s.files.Inspect(ctx, candidate.Source.Path)
		if cause != nil {
			return nil, nil, cause
		}
		if !actual.MatchesFile(candidate.Evidence) {
			return nil, nil, errors.New("Legacy content changed")
		}
		candidate.Signature = signature
		candidate.Evidence = actual
		retired = &candidate
		break
	}
	if object == nil {
		source := input.Path
		stored := evidence
		if retired != nil {
			source, stored = retired.Source.Path, retired.Evidence
		}
		for _, candidate := range legacy {
			if retired != nil {
				break
			}
			if candidate.Evidence.Kind != evidence.Kind || candidate.Evidence.Format != evidence.Format || candidate.Evidence.Fingerprint != evidence.Fingerprint {
				continue
			}
			// 外部源不能作为新用户的脆弱引用；先稳定复制到独立不可变对象，不改动原片。
			actual, _, cause := s.files.Inspect(ctx, candidate.Source.Path)
			if cause != nil {
				return nil, nil, cause
			}
			if actual.Kind != evidence.Kind || actual.Fingerprint != evidence.Fingerprint {
				return nil, nil, errors.New("Legacy content changed during upload")
			}
			source, stored = candidate.Source.Path, actual
			break
		}
		path, cause := s.files.Publish(ctx, source, stored)
		if cause != nil {
			return nil, nil, cause
		}
		object, err = lease.Publish(ctx, path, stored)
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
	return &domain.ContentBinding{Reused: reused, Generation: generation, Object: *object, Evidence: evidence, Legacy: retired}, lease.Close, nil
}

// Complete 只在旧逻辑资产已原子引用同一对象后回收其独立旧副本，不修改外部图库文件。
func (s *Uploads) Complete(ctx context.Context, binding domain.ContentBinding) error {
	if binding.Legacy == nil {
		return nil
	}
	current, err := s.catalog.ContentForPath(ctx, binding.Legacy.Source.Path)
	if err != nil {
		return err
	}
	if current == nil || current.Binding.Object.ID != binding.Object.ID {
		return errors.New("Legacy content migration not committed")
	}
	return s.files.RetireManaged(ctx, *binding.Legacy)
}

// uploadEvidence 只复用服务端接收流的证据。其他来源仍走稳定文件检查，发布和版本回读继续独立校验。
func (s *Uploads) uploadEvidence(ctx context.Context, input domain.StagedMedia) (domain.ContentEvidence, error) {
	if input.Evidence != nil && input.Evidence.Version == domain.ContentFingerprintVersion {
		return *input.Evidence, ctx.Err()
	}
	evidence, _, err := s.files.Inspect(ctx, input.Path)
	return evidence, err
}
