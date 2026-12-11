package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// ContentIndexStore 扩展现有索引存储供管理面和原生消费者复用，不提供删除原片的方法。
type ContentIndexStore interface {
	ContentInventoryStore
	// PlanContentIndex 仅查询 UUID，返回至多 5000 个不重叠批次，不读取原片。
	PlanContentIndex(context.Context) ([]domain.ContentIndexRange, error)
	// ContentIndexCounts 返回实时覆盖和封存状态，失败不计入 Ready。
	ContentIndexCounts(context.Context) (domain.ContentIndexCounts, error)
	// ContentIndexSignature 核对 source 的持久证据或当前不可变引用；ctx 可取消。
	ContentIndexSignature(context.Context, domain.ContentInventorySource, string) (bool, error)
	// SealInventory 在目录锁内再次检查完整覆盖，不能跳过未核验资产。
	SealInventory(context.Context) error
}

// ContentIndexQueue 管理独立回填 DAG，所有操作均受 ctx 取消约束；不影响其他队列。
type ContentIndexQueue interface {
	Overview(context.Context) (domain.ContentIndexQueueState, error)
	WithControl(context.Context, func(context.Context) error) error
	Start(context.Context, []domain.ContentIndexRange) error
	Pause(context.Context) error
	Resume(context.Context) error
	Retry(context.Context, string) error
}

// ContentIndexFiles 为覆盖核验提供稳定签名；首次指纹仍必须完整读取文件。
type ContentIndexFiles interface {
	ContentInventoryFiles
	InventorySignature(context.Context, domain.ContentInventorySource) (string, error)
}

// OrderedContentIndexStore 在原核验能力上提供排序身份快照和按 ID 重新读取的当前来源。
// ctx 取消终止查询；快照不持有事务，RecordInventory 仍负责拒绝扫描中发生的版本变化。
type OrderedContentIndexStore interface {
	ContentIndexStore
	PlanOrderedInventory(context.Context) ([]domain.ContentInventoryOrder, error)
	InventorySource(context.Context, string) (domain.ContentInventorySource, error)
}

// PendingOrderedContentIndexStore 恢复未封存任务时只选择尚无有效持久证据的资产。
// 不替代完整扫描、覆盖核验或封存；旧成功项不被宣称为本轮重新读取。
type PendingOrderedContentIndexStore interface {
	OrderedContentIndexStore
	PlanPendingInventory(context.Context) ([]domain.ContentInventoryOrder, error)
}

// ContentIndexFilesystem 提供稳定文件系统标识，设备号变化时仍须核对同一文件系统和文件身份。
type ContentIndexFilesystem interface {
	InventoryFilesystem(context.Context, domain.ContentInventorySource) (string, error)
}
