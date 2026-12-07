package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// MemoryStore 持久化回忆与成员，ctx 向数据库传播；不操作媒体原片或执行后台生成作业。
type MemoryStore interface {
	// MemoryAccess 检查 userID 是否为未删除 id 的 owner。
	MemoryAccess(ctx context.Context, userID, id string) (bool, error)
	// MutableAssetIDs 查询 userID 对 ids 的原修改权限，elevated 只允许本人锁定资产。
	MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error)
	// Memory 读取 id；searchMode 增加原隐藏人物过滤，调用方负责先检查访问。
	Memory(ctx context.Context, id string, searchMode bool) (domain.Memory, error)
	// MemoryIDs 对 userID 应用 query 排序和分页，空成员在应用加载后过滤。
	MemoryIDs(ctx context.Context, userID string, query domain.MemoryQuery) ([]string, error)
	// MemoryStatistics 统计 userID/query，不应用 id、分页及可见成员数量。
	MemoryStatistics(ctx context.Context, userID string, query domain.MemoryQuery) (int64, error)
	// CreateMemory 在事务内保存 userID/input 与已过滤 AssetIDs，提交后读取详情。
	CreateMemory(ctx context.Context, userID string, input domain.MemoryCreate) (domain.Memory, error)
	// UpdateMemory 修改 id 的 patch 后加载详情。
	UpdateMemory(ctx context.Context, id string, patch domain.MemoryPatch) (domain.Memory, error)
	// DeleteMemory 删除 id 及成员关系，不删除媒体。
	DeleteMemory(ctx context.Context, id string) error
	// MemoryAssetIDs 返回 id 中与 ids 相交的现有关联。
	MemoryAssetIDs(ctx context.Context, id string, ids []string) ([]string, error)
	// ChangeMemoryAssets 对 id 的 ids 增加或删除；成功后按原独立阶段触碰回忆更新时间。
	ChangeMemoryAssets(ctx context.Context, id string, ids []string, add bool) error
}
