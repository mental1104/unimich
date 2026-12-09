package jobqueue

import (
	"context"
	"encoding/json"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// QueueWorkerSidecarMetadataTask 在 ctx 下复用稳定 id 的失败恢复；payload 保持原 JSON，只有新 VIDEO 作业优先级为 2。
// 不启动元数据消费者、不移除活跃任务，不让强制刷新绕过原去重键。
func (s *Metadata) QueueWorkerSidecarMetadataTask(ctx context.Context, id string, payload json.RawMessage, assetType *string) error {
	priority := int64(1)
	if assetType != nil && *assetType == "VIDEO" {
		priority = 2
	}
	return recoverMetadataPayload(ctx, s.queue, id, payload, &bullmq.JobOptions{JobID: id, Priority: bullmq.Int64(priority)})
}
