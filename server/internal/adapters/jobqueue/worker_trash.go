package jobqueue

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
	"log/slog"
	"time"
)

var _ ports.WorkerAssetDeleteJobs = (*Background)(nil)

// QueueWorkerAssetDeletes 向原 backgroundTask addBulk 生成 AssetDelete，继承默认单次尝试和完成删除。
// ids 只来自受控数据库筛选，空批不连接 Redis；不按资产 ID 去重，保留原每次触发生成新任务语义。
func (b *Background) QueueWorkerAssetDeletes(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for index, id := range ids {
		specs[index] = bullmq.JobSpec{Name: "AssetDelete", Data: struct {
			ID           string `json:"id"`
			DeleteOnDisk bool   `json:"deleteOnDisk"`
		}{id, true}}
	}
	started := time.Now()
	_, err := b.queue.AddBulk(ctx, specs)
	if err != nil {
		slog.Error("Worker deletion batch enqueue failed", "count", len(ids), "duration_ms", time.Since(started).Milliseconds(), "error", err)
	} else {
		slog.Info("Worker deletion batch enqueued", "count", len(ids), "duration_ms", time.Since(started).Milliseconds())
	}
	return err
}
