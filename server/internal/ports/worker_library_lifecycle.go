package ports

import "context"

// WorkerLibraryLifecycleOptions 保存原不变环境边界；manual停用普通watch/cron，但可恢复显式目录监听已观察事件。
type WorkerLibraryLifecycleOptions struct {
	ManualScanOnly                                           bool
	DirectoryRoot, DirectoryRootsSetting, DirectoryStateRoot string
}

// WorkerLibraryLifecycleStore 拥有1337会话领导锁、借用库查询；Close释放自有会话而不关闭共享pool。
type WorkerLibraryLifecycleStore interface {
	TryWorkerLibraryLifecycleLeadership(context.Context) (bool, error)
	WorkerLibraries(context.Context, bool) ([]WorkerLibrary, error)
	Close() error
}

// WorkerLibraryLifecycleCron 拥有原LibraryScan定时器，更新不取消已开始tick，Close停止并收束全部自有tick。
type WorkerLibraryLifecycleCron interface {
	ConfigureWorkerLibraryLifecycle(context.Context, string, bool, func(context.Context) error) error
	Close() error
}
