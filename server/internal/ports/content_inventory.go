package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
)

// ContentComputer 对借用的原片流做远端计算；实例由单个批次拥有，不接触资产路径和数据库。
type ContentComputer interface {
	// InspectContent 消费size字节及旧recovery，返回证据、单文件失败码或传输错误；ctx取消终止连接。
	InspectContent(ctx context.Context, source io.Reader, size int64, recovery []byte) (domain.ContentEvidence, string, error)
}

// ContentInventoryStore 只保存存量核验证据；不提供开启全局门禁或删除原片的方法。
type ContentInventoryStore interface {
	// InventorySources 为 afterID 返回最多 pageSize 条资产，空页表示已到本轮末尾。
	InventorySources(ctx context.Context, afterID string, pageSize int) ([]domain.ContentInventorySource, error)
	// RecordInventory 仅在同一资产版本下写入 record，返回 false 表示扫描期间发生并发变化。
	RecordInventory(ctx context.Context, record domain.ContentInventoryRecord) (bool, error)
	// InventoryPendingCount 统计缺失/失败或数据库版本变化的资产，不声明外部源文件永远不变。
	InventoryPendingCount(ctx context.Context) (int64, error)
}

// ContentInventoryFiles 稳定读取服务端选定原片，失败与不支持格式均必须有明确状态。
type ContentInventoryFiles interface {
	// InspectInventory 生成 source 的完整逻辑文件证据；ctx 取消为错误，单文件问题在 Failure 中返回。
	InspectInventory(ctx context.Context, source domain.ContentInventorySource) (domain.ContentInventoryRecord, error)
}
