package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// PhotoInventoryGeneration 在 ctx 下确认全部有效照片都有证据，返回本次上传要固定的代数。
// 不封存全库，不容忍有效照片离线或缺证据；回收站和视频不在临时能力范围内。
func (s *ContentCatalog) PhotoInventoryGeneration(ctx context.Context) (int64, error) {
	q := sqlcgen.New(s.pool)
	generation, err := q.PhotoInventoryGeneration(ctx)
	if err != nil {
		return 0, err
	}
	pending, err := q.PhotoInventoryPendingCount(ctx, domain.ContentFingerprintVersion)
	if err != nil {
		return 0, err
	}
	if pending != 0 {
		return 0, errors.New("Photo inventory incomplete")
	}
	return generation, nil
}

// PhotoCandidates 只为服务端实读的 evidence 查询有效照片候选，避免逐次扫描旧文件。
// ctx 控制数据库查询；返回内部证据，命中仍须稳定读取，不能据此直接引用外部原片。
func (s *ContentCatalog) PhotoCandidates(ctx context.Context, evidence domain.ContentEvidence) ([]domain.LegacyContentEvidence, error) {
	rows, err := sqlcgen.New(s.pool).PhotoLegacyContentInventory(ctx, sqlcgen.PhotoLegacyContentInventoryParams{
		FingerprintVersion: int32(domain.ContentFingerprintVersion), CandidateKind: evidence.Kind, CandidateFormat: evidence.Format, CandidateFingerprint: evidence.Fingerprint,
	})
	if err != nil {
		return nil, err
	}
	converted := make([]sqlcgen.LegacyContentInventoryRow, len(rows))
	for i, row := range rows {
		converted[i] = sqlcgen.LegacyContentInventoryRow(row)
	}
	return legacyContentEvidence(converted), nil
}

// ErrMediaInventoryIncomplete 表示指定媒体仍有缺口；数据库错误不能被误当作未就绪。
var ErrMediaInventoryIncomplete = errors.New("Media inventory incomplete")

// MediaInventoryGeneration 独立核对一类有效媒体，不依赖另一类或全库封存。
func (s *ContentCatalog) MediaInventoryGeneration(ctx context.Context, kind string) (int64, error) {
	if kind != "IMAGE" && kind != "VIDEO" {
		return 0, errors.New("Invalid media inventory type")
	}
	q := sqlcgen.New(s.pool)
	generation, err := q.PhotoInventoryGeneration(ctx)
	if err != nil {
		return 0, err
	}
	pending, err := q.MediaInventoryPendingCount(ctx, sqlcgen.MediaInventoryPendingCountParams{FingerprintVersion: domain.ContentFingerprintVersion, MediaType: kind})
	if err != nil {
		return 0, err
	}
	if pending != 0 {
		return 0, ErrMediaInventoryIncomplete
	}
	return generation, nil
}

// MediaCandidates 仅选择同类型且指纹匹配的旧源；复用前仍稳定读取完整文件。
func (s *ContentCatalog) MediaCandidates(ctx context.Context, kind string, evidence domain.ContentEvidence) ([]domain.LegacyContentEvidence, error) {
	rows, err := sqlcgen.New(s.pool).MediaLegacyContentInventory(ctx, sqlcgen.MediaLegacyContentInventoryParams{FingerprintVersion: domain.ContentFingerprintVersion, MediaType: kind, CandidateKind: evidence.Kind, CandidateFormat: evidence.Format, CandidateFingerprint: evidence.Fingerprint})
	if err != nil {
		return nil, err
	}
	converted := make([]sqlcgen.LegacyContentInventoryRow, len(rows))
	for i, row := range rows {
		converted[i] = sqlcgen.LegacyContentInventoryRow(row)
	}
	return legacyContentEvidence(converted), nil
}
