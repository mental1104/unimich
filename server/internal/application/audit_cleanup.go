package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// AuditCleanup 按原服务的 16 表顺序清理审计记录，保留逐表提交和遇错终止。
type AuditCleanup struct{ store ports.AuditCleanupStore }

// NewAuditCleanup 借用 store；连接由进程装配层持有，应用不创建事务/迁移/定时器。
func NewAuditCleanup(store ports.AuditCleanupStore) *AuditCleanup { return &AuditCleanup{store: store} }

// HandleWorkerJob 只处理 backgroundTask/AuditTableCleanup；未知或已取消任务不访问存储。
// ctx 取消或任一表失败时立即结束，保留原无返回值结果，不伪造 success。
func (s *AuditCleanup) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "AuditTableCleanup" {
		return "", errors.New("unsupported audit cleanup job")
	}
	tables := [...]ports.WorkerAuditTable{ports.WorkerAuditAlbum, ports.WorkerAuditAlbumUser, ports.WorkerAuditAlbumAsset, ports.WorkerAuditAsset, ports.WorkerAuditAssetFace, ports.WorkerAuditAssetMetadata, ports.WorkerAuditAssetEdit, ports.WorkerAuditMemory, ports.WorkerAuditMemoryAsset, ports.WorkerAuditPartner, ports.WorkerAuditPerson, ports.WorkerAuditPersonGroup, ports.WorkerAuditStack, ports.WorkerAuditUser, ports.WorkerAuditUserMetadata, ports.WorkerAuditAssetOcr}
	for _, table := range tables {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if _, err := s.store.CleanupWorkerAudit(ctx, table); err != nil {
			return "", err
		}
	}
	return "", nil
}
