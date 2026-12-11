package content

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
)

// MediaProofSources 将免传开关和覆盖按媒体类型隔离；旧客户端仍可用原挑战协议。
type MediaProofSources struct {
	uploads        *Uploads
	photos, videos bool
}

func NewMediaProofSources(uploads *Uploads, photos, videos bool) *MediaProofSources {
	return &MediaProofSources{uploads: uploads, photos: photos, videos: videos}
}

// ReadyMedia 不查询文件存在性；关闭或覆盖未完成只关闭对应类型。
func (s *MediaProofSources) ReadyMedia(ctx context.Context, kind string) (bool, error) {
	if !(kind == "IMAGE" && s.photos || kind == "VIDEO" && s.videos) || !s.uploads.mediaAllowed(kind) {
		return false, nil
	}
	_, err := s.uploads.catalog.MediaInventoryGeneration(ctx, kind)
	if errors.Is(err, postgres.ErrMediaInventoryIncomplete) {
		return false, nil
	}
	return err == nil, err
}

// PossessionSource 保留原端口形状；分类型服务必须使用下方带类型的入口。
func (s *MediaProofSources) PossessionSource(ctx context.Context, digest []byte, size int64) (io.ReadCloser, error) {
	return nil, nil
}

// PossessionSourceFor 只选择指定媒体候选，未知哈希不能改变响应或绕开视频开关。
func (s *MediaProofSources) PossessionSourceFor(ctx context.Context, kind string, digest []byte, size int64) (io.ReadCloser, error) {
	if !(kind == "IMAGE" && s.photos || kind == "VIDEO" && s.videos) || !s.uploads.mediaAllowed(kind) {
		return nil, nil
	}
	// Issue已独立核验类型覆盖；提交仍由上传事务重核，证明窗口内不重复扫描整个类型。
	binding, err := s.uploads.catalog.MediaPossessionVersion(ctx, kind, digest, size)
	if err != nil {
		return nil, err
	}
	if binding != nil {
		return s.uploads.files.OpenVersion(ctx, binding.Object, binding.Evidence)
	}
	candidate, err := s.uploads.catalog.MediaPossessionInventory(ctx, kind, digest)
	if err != nil || candidate == nil {
		return nil, err
	}
	source, err := s.uploads.catalog.LegacySource(ctx, *candidate)
	if err != nil {
		return nil, err
	}
	candidate.Source = source
	return s.uploads.files.OpenLegacyVersion(ctx, *candidate)
}

var _ ports.ContentMediaPossessionSources = (*MediaProofSources)(nil)
