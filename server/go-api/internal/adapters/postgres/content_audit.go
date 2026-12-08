package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AuditSources 以只读查询按 afterID/pageSize 读取旧数据库，无新表、迁移或资产写入依赖。
func (s *ContentCatalog) AuditSources(ctx context.Context, afterID string, pageSize int32) ([]domain.ContentInventorySource, error) {
	rows, err := sqlcgen.New(s.pool).AuditContentSources(ctx, sqlcgen.AuditContentSourcesParams{AfterID: afterID, PageSize: pageSize})
	if err != nil {
		return nil, err
	}
	result := make([]domain.ContentInventorySource, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.ContentInventorySource{ID: r.ID, UserID: r.OwnerId, UpdateID: r.UpdateId, Path: r.SourcePath, Checksum: r.SourceChecksum, Recovery: r.BackupMetadata, Offline: r.IsOffline, InitialChecksum: r.InitialChecksum})
	}
	return result, nil
}
