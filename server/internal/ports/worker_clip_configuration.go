package ports

import "context"

// WorkerCLIPConfigurationStore 共享配置与任务使用的512锁/维数状态；各阶段保留原独立提交。
type WorkerCLIPConfigurationStore interface {
	WithWorkerCLIPConfigurationLock(context.Context, func() error) error
	WorkerCLIPConfigurationDimension(context.Context) (int, error)
	ResetWorkerSmartSearchDimension(context.Context, int) error
	ClearWorkerCLIPConfiguration(context.Context) error
}
