package jobqueue

import (
	"context"
	"encoding/json"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// QueueWorkerMetadataExtraction 在ctx下复用已验证的稳定id恢复原语；仅新VIDEO作业优先级2，保留旧失败作业opts。
// payload为原对象，不删除已活跃/完成保留任务，不额外绕过去重。
func (s *Metadata) QueueWorkerMetadataExtraction(ctx context.Context, id string, payload json.RawMessage, assetType string) error {
	priority := int64(1)
	if assetType == "VIDEO" {
		priority = 2
	}
	return recoverMetadataPayload(ctx, s.queue, id, payload, &bullmq.JobOptions{JobID: id, Priority: bullmq.Int64(priority)})
}
