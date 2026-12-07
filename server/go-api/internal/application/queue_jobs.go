package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// EmptyQueueJobs 在 ctx 下清理 name 的等待任务，failed 决定是否额外清理最多 1000 个失败项。
// 调用前必须已校验管理员和 queueJob.delete；无效队列不触碰 Redis，部分清理失败按原语义返回错误而不回填任务。
func (s *ManualJobs) EmptyQueueJobs(ctx context.Context, name string, failed bool) error {
	if !domain.ValidQueueName(name) {
		return fault(domain.Invalid, "Invalid queue name")
	}
	return s.producer.EmptyQueueJobs(ctx, name, failed)
}

// QueueJobs 在 ctx 下查询 name 的真实作业；nil statuses 使用原六种状态，重复状态去重并保留首次顺序。
// 无效名称/状态返回 DTO 错误；只读查询不修改暂停意图、任务或队列 metadata。
func (s *ManualJobs) QueueJobs(ctx context.Context, name string, statuses []string) ([]domain.QueueJob, error) {
	if !domain.ValidQueueName(name) {
		return nil, fault(domain.Invalid, "Invalid queue name")
	}
	if statuses == nil {
		statuses = []string{"active", "failed", "completed", "delayed", "waiting", "paused"}
	}
	items := make([]string, 0, len(statuses)+1)
	seen := map[string]bool{}
	for _, status := range statuses {
		switch status {
		case "active", "failed", "completed", "delayed", "waiting", "paused":
		default:
			return nil, fault(domain.Invalid, "Invalid queue job status")
		}
		if !seen[status] {
			items = append(items, status)
			seen[status] = true
		}
	}
	// 新版 BullMQ 暂停期间仍把任务留在 waiting；原接口保留旧 paused 并补入 waiting。
	if seen["paused"] && !seen["waiting"] {
		items = append(items, "waiting")
	}
	return s.producer.SearchQueueJobs(ctx, name, items)
}
