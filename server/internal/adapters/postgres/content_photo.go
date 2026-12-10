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
