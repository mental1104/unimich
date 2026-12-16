package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// InventorySources 从 afterID 后读取最多 pageSize 条全库资产，顺序稳定；不按用户或删除状态遗漏存量。
func (s *ContentCatalog) InventorySources(ctx context.Context, afterID string, pageSize int) ([]domain.ContentInventorySource, error) {
	if pageSize < 1 || pageSize > 500 {
		return nil, errors.New("Invalid content inventory page size")
	}
	rows, err := sqlcgen.New(s.pool).ContentInventorySources(ctx, sqlcgen.ContentInventorySourcesParams{AfterID: afterID, PageSize: int32(pageSize)})
	if err != nil {
		return nil, err
	}
	result := make([]domain.ContentInventorySource, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.ContentInventorySource{ID: row.ID, UserID: row.OwnerId, UpdateID: row.UpdateId, Path: row.SourcePath, Checksum: row.SourceChecksum, Recovery: row.BackupMetadata, Offline: row.IsOffline, InitialChecksum: row.InitialChecksum})
	}
	return result, nil
}

// RecordInventory 在 ctx 下只给 record.Source 的同一资产版本写入结果；变化返回 false，不能当成成功。
// 签名以内部 JSON 记录资产版本、源路径与 inode；既不进入公开 API，也不包含 EXIF。
func (s *ContentCatalog) RecordInventory(ctx context.Context, record domain.ContentInventoryRecord) (bool, error) {
	return s.recordInventory(ctx, sqlcgen.New(s.pool), record)
}

func (s *ContentCatalog) recordInventory(ctx context.Context, q *sqlcgen.Queries, record domain.ContentInventoryRecord) (bool, error) {
	params := sqlcgen.RecordContentInventoryParams{AssetID: record.Source.ID, UpdateID: record.Source.UpdateID, PolicyVersion: domain.ContentFingerprintVersion, Status: "failed"}
	if record.Failure != "" {
		params.ErrorCode = &record.Failure
	} else {
		e, methodError := pinInventoryMethod(ctx, q, record.Source, record.Evidence)
		if methodError != nil {
			return false, methodError
		}
		if e.Version != domain.ContentFingerprintVersion || record.Signature == "" || e.Size <= 0 || len(e.FileSHA1) != 20 || len(e.FileSHA256) != 32 || e.Fingerprint == "" {
			return false, errors.New("Incomplete inventory evidence")
		}
		raw, err := json.Marshal(struct {
			UpdateID   string `json:"updateId"`
			Path       string `json:"path"`
			File       string `json:"file"`
			Filesystem string `json:"filesystem,omitempty"`
		}{record.Source.UpdateID, record.Source.Path, record.Signature, record.Filesystem})
		if err != nil {
			return false, err
		}
		signature := string(raw)
		params.Status, params.Signature = "ready", &signature
		params.Kind, params.Format, params.Fingerprint = &e.Kind, &e.Format, &e.Fingerprint
		params.FileSha1, params.FileSha256 = e.FileSHA1, e.FileSHA256
	}
	count, err := q.RecordContentInventory(ctx, params)
	return count == 1, err
}

// InventoryPendingCount 返回未核验、失败或资产版本已变化的条数；不会把 catalog.ready 改为 true。
func (s *ContentCatalog) InventoryPendingCount(ctx context.Context) (int64, error) {
	return sqlcgen.New(s.pool).ContentInventoryPendingCount(ctx, domain.ContentFingerprintVersion)
}
