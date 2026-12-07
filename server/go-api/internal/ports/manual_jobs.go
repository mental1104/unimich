package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ManualJobProducer 接入原 worker 的原队列，不把请求受理当成任务执行完成。
type ManualJobProducer interface {
	// QueueIsActive 在 ctx 下只读取 name 的执行中计数，保留旧 start 在入队前的原检查边界。
	QueueIsActive(ctx context.Context, name string) (bool, error)
	// ClearFailedQueue 在 ctx 下仅清理 name 的最多 1000 个失败任务，保留等待任务及其他状态。
	ClearFailedQueue(ctx context.Context, name string) error
	// QueueSnapshot 在 ctx 下读取 name 的真实 Redis 暂停标记和六状态计数，不附加数据库进度。
	QueueSnapshot(ctx context.Context, name string) (domain.QueueStatus, error)
	// PendingLibraryImports 在 ctx 下按原队列范围读取 LibrarySyncFiles 的图库/路径，保留跨图库差异并去重。
	PendingLibraryImports(ctx context.Context) ([]domain.LibraryImportPath, error)
	// EmptyQueueJobs 在 ctx 下删除 name 的等待/优先任务；includeFailed 时再清理最多 1000 个失败任务，保留延迟、完成和执行中任务。
	EmptyQueueJobs(ctx context.Context, name string, includeFailed bool) error
	// SearchQueueJobs 在 ctx 的取消/超时范围内只读 name 队列，statuses 为已验证原枚举；返回原顺序及最多每状态 1001 个任务。
	SearchQueueJobs(ctx context.Context, name string, statuses []string) ([]domain.QueueJob, error)
	// EnqueueManual 在 ctx 下投递已由应用映射的 job，返回实际队列 ID；不去重、不手写 Redis 任务状态。
	EnqueueManual(ctx context.Context, job domain.ManualJob) (string, error)
}
