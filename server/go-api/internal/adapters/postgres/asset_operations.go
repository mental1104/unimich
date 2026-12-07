package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// BulkUploadChecks 在 ctx 下应用原已配置备份指纹策略；返回原 clientChecksum 顺序，不排除回收站。
func (s *MediaStore) BulkUploadChecks(ctx context.Context, userID string, checksums [][]byte) ([]domain.UploadMatch, error) {
	library, e := s.backup.Library()
	if e != nil {
		return nil, e
	}
	rows, e := s.q.BulkUploadChecks(ctx, sqlcgen.BulkUploadChecksParams{OwnerID: userID, Checksums: checksums, BackupLibrary: library})
	if e != nil {
		return nil, e
	}
	out := make([]domain.UploadMatch, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.UploadMatch{ID: row.ID, Checksum: row.MatchedChecksum, Trashed: row.DeletedAt != nil})
	}
	return out, nil
}

// AssetTaskTypes 在 ctx 下把原类型查询转换为 id 映射，仅用于本批 metadata 优先级。
func (s *MediaStore) AssetTaskTypes(ctx context.Context, ids []string) (map[string]string, error) {
	rows, e := s.q.AssetTaskTypes(ctx, ids)
	if e != nil {
		return nil, e
	}
	result := make(map[string]string, len(rows))
	for _, row := range rows {
		result[row.ID] = string(row.Type)
	}
	return result, nil
}

// QueueAssetTasks 在 ctx 下按原阶段规则更新 ids 的原账本；SQL DISTINCT 保留一次代次更新。
func (s *MediaStore) QueueAssetTasks(ctx context.Context, ids []string, task string, metadataForce bool) error {
	return s.q.QueueRequestedAssetTasks(ctx, sqlcgen.QueueRequestedAssetTasksParams{Ids: ids, Task: task, ResetAttempts: metadataForce})
}

// FailAssetTasks 在 ctx 下记录原派发失败，message 截断为原上限，不改变尝试次数或代次。
func (s *MediaStore) FailAssetTasks(ctx context.Context, ids []string, task, message string) error {
	runes := []rune(message)
	if len(runes) > 4000 {
		message = string(runes[:4000])
	}
	return s.q.FailRequestedAssetTasks(ctx, sqlcgen.FailRequestedAssetTasksParams{Ids: ids, Task: task, Message: message})
}
