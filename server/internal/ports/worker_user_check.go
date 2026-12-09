package ports

import (
	"context"
	"time"
)

// WorkerUserDeletePolicy 读取当前完整配置中的用户删除等待日数，不缓存检查任务之间的策略。
type WorkerUserDeletePolicy interface {
	WorkerUserDeleteDays(ctx context.Context) (int, error)
}

// WorkerUserDeleteSelection 只读取严格早于 cutoff 的软删除用户 ID，不执行删除或改变状态。
type WorkerUserDeleteSelection interface {
	WorkerUsersBefore(ctx context.Context, cutoff time.Time) ([]string, error)
}

// WorkerUserDeleteJobs 批量投递原 UserDelete(id)，不添加 force、去重 ID 或改变后续永久删除的保护逻辑。
type WorkerUserDeleteJobs interface {
	QueueWorkerUserDeletes(ctx context.Context, ids []string) error
}
