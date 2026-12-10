package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// InventorySealed 仅查询首次完整核验的封存标志；不扫描照片、不把数据库错误当作尚未就绪。
func (s *ContentCatalog) InventorySealed(ctx context.Context) (bool, error) {
	return sqlcgen.New(s.pool).ContentFeatureSealed(ctx, domain.ContentFingerprintVersion)
}

// LegacyInventory 在 ctx 下要求全库旧资产有可用证据，返回待逐文件核验的内部源，不暴露给客户端。
// metadata 更新的 updateId 不改变文件身份；实际路径、完整摘要和 inode 签名仍必须匹配。
func (s *ContentCatalog) LegacyInventory(ctx context.Context) ([]domain.LegacyContentEvidence, error) {
	q := sqlcgen.New(s.pool)
	sealed, err := q.ContentFeatureSealed(ctx, domain.ContentFingerprintVersion)
	if err != nil {
		return nil, err
	}
	if !sealed {
		return nil, errors.New("Content inventory is not sealed")
	}
	rows, err := q.LegacyContentInventory(ctx, domain.ContentFingerprintVersion)
	if err != nil {
		return nil, err
	}
	return legacyContentEvidence(rows), nil
}

// legacyContentEvidence 把已查询 rows 转为内部候选；未完成的证据保持空值，交由调用方拒绝。
func legacyContentEvidence(rows []sqlcgen.LegacyContentInventoryRow) []domain.LegacyContentEvidence {
	result := make([]domain.LegacyContentEvidence, 0, len(rows))
	for _, r := range rows {
		entry := domain.LegacyContentEvidence{Managed: r.Managed, HasRecovery: r.HasRecovery, Source: domain.ContentInventorySource{ID: r.ID, UserID: r.OwnerId, UpdateID: r.UpdateId, Path: r.SourcePath, Checksum: r.SourceChecksum, Offline: r.IsOffline, InitialChecksum: r.InitialChecksum}}
		var signature struct {
			Path string `json:"path"`
			File string `json:"file"`
		}
		if !r.IsOffline && r.Status != nil && *r.Status == "ready" && r.Signature != nil && r.Kind != nil && r.Format != nil && r.Fingerprint != nil && json.Unmarshal([]byte(*r.Signature), &signature) == nil && signature.Path == r.SourcePath && signature.File != "" && len(r.FileSHA1) == 20 && len(r.FileSHA256) == 32 && (len(r.SourceChecksum) == 0 || bytes.Equal(r.SourceChecksum, r.FileSHA1)) {
			entry.Evidence = domain.ContentEvidence{Version: domain.ContentFingerprintVersion, Kind: *r.Kind, Format: *r.Format, Fingerprint: *r.Fingerprint, FileSHA1: r.FileSHA1, FileSHA256: r.FileSHA256}
			entry.Signature = signature.File
		}
		result = append(result, entry)
	}
	return result
}

// LegacySource 只为发生变化或实际命中的 source 加载恢复配方，稳定全库门禁保持小记录流量。
func (s *ContentCatalog) LegacySource(ctx context.Context, source domain.LegacyContentEvidence) (domain.ContentInventorySource, error) {
	result := source.Source
	if source.HasRecovery {
		recipe, err := sqlcgen.New(s.pool).ContentLegacyRecovery(ctx, result.ID)
		if err != nil {
			return result, err
		}
		result.Recovery = recipe
	}
	return result, nil
}

// SealInventory 只在显式核验完成后记录封存；后续每次上传仍重新验证所有旧源的签名。
func (s *ContentCatalog) SealInventory(ctx context.Context) error {
	// 与延迟的资产身份变更触发器及上传提交锁定同一行，覆盖检查与封存必须原子排序。
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var generation int64
	if err = tx.QueryRow(ctx, `SELECT generation FROM public.fork_content_catalog WHERE "fingerprintVersion"=1 FOR UPDATE`).Scan(&generation); err != nil {
		return err
	}
	q := sqlcgen.New(tx)
	pending, err := q.ContentInventoryPendingCount(ctx, domain.ContentFingerprintVersion)
	if err != nil {
		return err
	}
	if pending != 0 {
		return errors.New("Content inventory incomplete")
	}
	if err = q.SealContentInventory(ctx, domain.ContentFingerprintVersion); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InventoryGeneration 固定同步上传开始时的存量代数；提交事务重新锁定同一行核对，未知新资产不能插入空隙。
func (s *ContentCatalog) InventoryGeneration(ctx context.Context) (int64, error) {
	return sqlcgen.New(s.pool).ContentInventoryGeneration(ctx)
}
