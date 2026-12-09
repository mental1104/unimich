package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.AuditCleanupStore = (*IdentityStore)(nil)

// CleanupWorkerAudit 对 table 选择固定 sqlc 语句；ctx 控制取消，非法枚举失败且不发出 SQL。
// 返回直接删除行数及原 Node pg.message 形式错误；没有跨表事务或全局恢复动作。
func (s *IdentityStore) CleanupWorkerAudit(ctx context.Context, table ports.WorkerAuditTable) (int64, error) {
	var count int64
	var err error
	switch table {
	case ports.WorkerAuditAlbum:
		count, err = s.queries.CleanupWorkerAuditAlbum(ctx)
	case ports.WorkerAuditAlbumUser:
		count, err = s.queries.CleanupWorkerAuditAlbumUser(ctx)
	case ports.WorkerAuditAlbumAsset:
		count, err = s.queries.CleanupWorkerAuditAlbumAsset(ctx)
	case ports.WorkerAuditAsset:
		count, err = s.queries.CleanupWorkerAuditAsset(ctx)
	case ports.WorkerAuditAssetFace:
		count, err = s.queries.CleanupWorkerAuditAssetFace(ctx)
	case ports.WorkerAuditAssetMetadata:
		count, err = s.queries.CleanupWorkerAuditAssetMetadata(ctx)
	case ports.WorkerAuditAssetEdit:
		count, err = s.queries.CleanupWorkerAuditAssetEdit(ctx)
	case ports.WorkerAuditMemory:
		count, err = s.queries.CleanupWorkerAuditMemory(ctx)
	case ports.WorkerAuditMemoryAsset:
		count, err = s.queries.CleanupWorkerAuditMemoryAsset(ctx)
	case ports.WorkerAuditPartner:
		count, err = s.queries.CleanupWorkerAuditPartner(ctx)
	case ports.WorkerAuditPerson:
		count, err = s.queries.CleanupWorkerAuditPerson(ctx)
	case ports.WorkerAuditPersonGroup:
		count, err = s.queries.CleanupWorkerAuditPersonGroup(ctx)
	case ports.WorkerAuditStack:
		count, err = s.queries.CleanupWorkerAuditStack(ctx)
	case ports.WorkerAuditUser:
		count, err = s.queries.CleanupWorkerAuditUser(ctx)
	case ports.WorkerAuditUserMetadata:
		count, err = s.queries.CleanupWorkerAuditUserMetadata(ctx)
	case ports.WorkerAuditAssetOcr:
		count, err = s.queries.CleanupWorkerAuditAssetOcr(ctx)
	default:
		return 0, errors.New("unsupported worker audit table")
	}
	return count, workerStoreFailure(err)
}
