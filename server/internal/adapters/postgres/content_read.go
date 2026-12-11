package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// ContentForPath 在 ctx 下解析内部 path；多条当前引用共用逻辑路径时拒绝猜测版本。
func (s *ContentCatalog) ContentForPath(ctx context.Context, path string) (*domain.ContentPathVersion, error) {
	rows, err := sqlcgen.New(s.pool).ContentForPath(ctx, path)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if len(rows) != 1 {
		return nil, errors.New("Ambiguous logical content path")
	}
	r := rows[0]
	object := domain.ContentObject{ID: r.ID, Path: r.Path, State: r.State, Evidence: domain.ContentEvidence{Version: int(r.FingerprintVersion), Kind: r.Kind, Format: r.Format, Fingerprint: r.Fingerprint, FileSHA256: r.FileSHA256, Size: r.ByteSize}}
	evidence := domain.ContentEvidence{Version: int(r.FingerprintVersion), Kind: r.Kind, Format: r.Format, Fingerprint: r.Fingerprint, FileSHA1: r.VersionSha1, FileSHA256: r.VersionSha256, Size: r.FileSize, Recovery: r.Recovery}
	return &domain.ContentPathVersion{Binding: domain.ContentBinding{Object: object, Evidence: evidence}, ModifiedAt: r.FileModifiedAt}, nil
}

// PossessionVersion 为已登录持有证明流程选择完整文件候选；缺失返回 nil，不代表公开存在回执。
func (s *ContentCatalog) PossessionVersion(ctx context.Context, sha256 []byte, size int64) (*domain.ContentBinding, error) {
	r, err := sqlcgen.New(s.pool).ContentPossessionVersion(ctx, sqlcgen.ContentPossessionVersionParams{FileSHA256: sha256, FileSize: size})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	object := domain.ContentObject{ID: r.ID, Path: r.Path, State: r.State, Evidence: domain.ContentEvidence{Version: int(r.FingerprintVersion), Kind: r.Kind, Format: r.Format, Fingerprint: r.Fingerprint, FileSHA256: r.FileSHA256, Size: r.ByteSize}}
	evidence := domain.ContentEvidence{Version: int(r.FingerprintVersion), Kind: r.Kind, Format: r.Format, Fingerprint: r.Fingerprint, FileSHA1: r.VersionSha1, FileSHA256: r.VersionSha256, Size: r.FileSize, Recovery: r.Recovery}
	return &domain.ContentBinding{Object: object, Evidence: evidence}, nil
}

// MediaPossessionVersion 以完整摘要和资产媒体类型共同选择内部版本。
func (s *ContentCatalog) MediaPossessionVersion(ctx context.Context, kind string, digest []byte, size int64) (*domain.ContentBinding, error) {
	r, err := sqlcgen.New(s.pool).MediaPossessionVersion(ctx, sqlcgen.MediaPossessionVersionParams{FileSHA256: digest, FileSize: size, MediaType: kind})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	object := domain.ContentObject{ID: r.ID, Path: r.Path, State: r.State, Evidence: domain.ContentEvidence{Version: int(r.FingerprintVersion), Kind: r.Kind, Format: r.Format, Fingerprint: r.Fingerprint, FileSHA256: r.FileSHA256, Size: r.ByteSize}}
	evidence := domain.ContentEvidence{Version: int(r.FingerprintVersion), Kind: r.Kind, Format: r.Format, Fingerprint: r.Fingerprint, FileSHA1: r.VersionSha1, FileSHA256: r.VersionSha256, Size: r.FileSize, Recovery: r.Recovery}
	return &domain.ContentBinding{Object: object, Evidence: evidence}, nil
}

// MediaPossessionInventory 仅加载完整摘要匹配的一条有效旧源，不为免传遍历整个图库。
func (s *ContentCatalog) MediaPossessionInventory(ctx context.Context, kind string, digest []byte) (*domain.LegacyContentEvidence, error) {
	rows, err := sqlcgen.New(s.pool).MediaPossessionInventory(ctx, sqlcgen.MediaPossessionInventoryParams{FingerprintVersion: domain.ContentFingerprintVersion, MediaType: kind, FileSha256: digest})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	converted := []sqlcgen.LegacyContentInventoryRow{sqlcgen.LegacyContentInventoryRow(rows[0])}
	evidence := legacyContentEvidence(converted)
	if len(evidence) == 0 || evidence[0].Signature == "" {
		return nil, nil
	}
	return &evidence[0], nil
}
