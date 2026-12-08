package application

import (
	"context"
	"errors"

	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// ContentInventorySummary 描述一轮扫描的完整/失败/并发变化数量，Pending 包含扫描中新增的资产。
// 扫描完成只是核验证据，不代表内容存储可启用或旧文件可以回收。
type ContentInventorySummary struct{ Scanned, Verified, Failed, Changed, Pending int64 }

// ContentInventory 串行分批核验存量，限制磁盘与内存压力；与每次新上传的同步生命周期独立。
// 单文件失败会持久记录并继续；数据库失败或取消立即停止，重跑重新检查，绝不跳过未知存量。
type ContentInventory struct {
	store ports.ContentInventoryStore
	files ports.ContentInventoryFiles
}

// NewContentInventory 借用 store/files 构造只核验的用例，不启动后台任务或隐式执行迁移。
func NewContentInventory(store ports.ContentInventoryStore, files ports.ContentInventoryFiles) *ContentInventory {
	return &ContentInventory{store: store, files: files}
}

// Run 从全库最小 UUID 开始扫描；每页最多 100 条，返回累计结果或停止原因。
// 保存前的版本检查与最终 Pending 防止把扫描中发生的更新或新增资产算作完整覆盖。
func (s *ContentInventory) Run(ctx context.Context) (ContentInventorySummary, error) {
	var summary ContentInventorySummary
	after := "00000000-0000-0000-0000-000000000000"
	for {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		page, err := s.store.InventorySources(ctx, after, 100)
		if err != nil {
			return summary, err
		}
		if len(page) == 0 {
			break
		}
		for _, source := range page {
			if source.ID <= after {
				return summary, errors.New("Content inventory cursor did not advance")
			}
			record, err := s.files.InspectInventory(ctx, source)
			if err != nil {
				return summary, err
			}
			stored, err := s.store.RecordInventory(ctx, record)
			if err != nil {
				return summary, err
			}
			summary.Scanned++
			if !stored {
				summary.Changed++
			} else if record.Failure != "" {
				summary.Failed++
			} else {
				summary.Verified++
			}
			after = source.ID
		}
	}
	var err error
	summary.Pending, err = s.store.InventoryPendingCount(ctx)
	return summary, err
}
