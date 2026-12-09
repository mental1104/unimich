package ports

import "context"

// WorkerAuditTable 是原审计清理的固定表集合；不能从 HTTP/任务 payload 转换任意字符串为表名。
type WorkerAuditTable uint8

// 审计清理表按原 SyncService 调用顺序定义，零值无效；每个值只映射一条 sqlc 静态查询。
const (
	WorkerAuditAlbum WorkerAuditTable = iota + 1
	WorkerAuditAlbumUser
	WorkerAuditAlbumAsset
	WorkerAuditAsset
	WorkerAuditAssetFace
	WorkerAuditAssetMetadata
	WorkerAuditAssetEdit
	WorkerAuditMemory
	WorkerAuditMemoryAsset
	WorkerAuditPartner
	WorkerAuditPerson
	WorkerAuditPersonGroup
	WorkerAuditStack
	WorkerAuditUser
	WorkerAuditUserMetadata
	WorkerAuditAssetOcr
)

// AuditCleanupStore 只清理固定审计表，不读取媒体、不改变同步 checkpoint 或业务实体。
type AuditCleanupStore interface {
	// CleanupWorkerAudit 在 ctx 下独立提交 table 的 deletedAt < 数据库 now()-31天 删除，返回行数或原错误。
	CleanupWorkerAudit(ctx context.Context, table WorkerAuditTable) (int64, error)
}
