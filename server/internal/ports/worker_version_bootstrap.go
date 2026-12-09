package ports

import "context"

// WorkerVersionBootstrapStore 保留原 800 长期单例与 500 历史临界区，历史记录逐次独立提交。
// 资源由装配层关闭；所有查询接受 ctx，不在实现中创建迁移或修改旧记录。
type WorkerVersionBootstrapStore interface {
	TryWorkerVersionLeadership(ctx context.Context) (bool, error)
	WithWorkerVersionHistoryLock(ctx context.Context, callback func() error) error
	LatestWorkerVersion(ctx context.Context) (*string, error)
	AppendWorkerVersion(ctx context.Context, version string) error
}

// WorkerVersionHistoryRules 严格解析 previous 并判断是否早于原记忆重建阈值；非法版本返回原解析错误。
type WorkerVersionHistoryRules interface {
	WorkerVersionNeedsMemories(ctx context.Context, previous string) (bool, error)
}

// WorkerVersionBootstrapJobs 只产生原版本检查和记忆补建任务，不能借此执行任务或清空队列。
type WorkerVersionBootstrapJobs interface {
	QueueWorkerVersionCheck(ctx context.Context) error
	QueueWorkerMemoryGeneration(ctx context.Context) error
}

// WorkerVersionSchedule 在当前进程本地时区按 minute 的每小时零秒触发 tick。
// minute 为 0..59；调度器拥有计时器，关闭时取消并等待所有已启动 tick。
type WorkerVersionSchedule interface {
	ScheduleWorkerVersionCheck(ctx context.Context, minute int, tick func(context.Context) error) error
}
