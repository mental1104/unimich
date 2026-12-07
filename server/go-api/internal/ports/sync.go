package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// SyncStore 定义原会话检查点及有上界的增量查询，不建立第二套审计历史，也不更改媒体数据。
type SyncStore interface {
	// SyncProjectionPage 在ctx下执行固定查询枚举；类型化sqlc行只投影原合同字段，不接受任意SQL或更新检查点。
	SyncProjectionPage(ctx context.Context, query domain.SyncReadQuery, options domain.SyncReadOptions) ([]domain.SyncProjectionRow, error)
	// SyncAcks 在 ctx 下返回 sessionID 本身的确认，不能借同步身份访问其他会话。
	SyncAcks(ctx context.Context, sessionID string) ([]domain.SyncAck, error)
	// SetSyncAcks 在 ctx 下原子保存 sessionID 的 acks；同类型最后值由用例选定。
	SetSyncAcks(ctx context.Context, sessionID string, acks []domain.SyncAck) error
	// DeleteSyncAcks 在 ctx 下删除 sessionID 的 types；nil 表示全部，非 nil 只能为非空类型列表。
	DeleteSyncAcks(ctx context.Context, sessionID string, types []string) error
	// ResetSync 在 ctx 下原子清除 sessionID 的确认及 pendingReset，不改动其他会话。
	ResetSync(ctx context.Context, sessionID string) error
	// SyncPending 在 ctx 下读取 sessionID 当前的重置标记，不能只依赖认证时的缓存副本。
	SyncPending(ctx context.Context, sessionID string) (bool, error)
	// SyncNow 在 ctx 下取得原 immich_uuid_v7(now()-1ms) 上界，保持与原审计游标的同一时钟。
	SyncNow(ctx context.Context) (string, error)
	// SyncAssets 在 ctx 下按 userID/nowID/after 查询至多 SyncPageSize 条本人资产。
	SyncAssets(ctx context.Context, userID, nowID string, after *string) ([]domain.SyncAsset, error)
	// SyncAssetDeletes 在 ctx 下按 userID/nowID/after 查询本人永久删除审计的下一批。
	SyncAssetDeletes(ctx context.Context, userID, nowID string, after *string) ([]domain.SyncAssetDelete, error)
	// SyncEXIFs 在 ctx 下按 userID/nowID/after 查询本人资产的下一批真实 EXIF。
	SyncEXIFs(ctx context.Context, userID, nowID string, after *string) ([]domain.SyncEXIF, error)
	// SyncUsers 在 ctx 下查询 nowID/after 范围的公开用户，authOnly 为真时严格限定 userID。
	SyncUsers(ctx context.Context, userID, nowID string, after *string, authOnly bool) ([]domain.SyncUser, error)
	// SyncUserDeletes 在 ctx 下查询 nowID/after 范围的原公开用户删除审计。
	SyncUserDeletes(ctx context.Context, nowID string, after *string) ([]domain.SyncUserDelete, error)
}
