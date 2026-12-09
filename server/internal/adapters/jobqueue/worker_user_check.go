package jobqueue

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
)

var _ ports.WorkerUserDeleteJobs = (*Background)(nil)

// QueueWorkerUserDeletes 将 ids 一次 addBulk 入原 backgroundTask，空集合不连接 Redis。
// 只传原 id 字段，不复用显式含 force 的管理 API 生产者；无自定义 jobId，重复检查会重复生成任务。
func (b *Background) QueueWorkerUserDeletes(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for index, id := range ids {
		specs[index] = bullmq.JobSpec{Name: "UserDelete", Data: struct {
			ID string `json:"id"`
		}{id}}
	}
	_, err := b.queue.AddBulk(ctx, specs)
	return err
}
