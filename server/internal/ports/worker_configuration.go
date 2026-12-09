package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerConfigurationCache 提供角色完整配置及原失效边界；读取结果只读，清除不把事件 payload 写入缓存。
type WorkerConfigurationCache interface {
	WorkerConfiguration(ctx context.Context, withCache bool) (map[string]any, error)
	ClearWorkerConfigurationCache(ctx context.Context) error
}

// WorkerLoggingConfiguration 在 ctx 下应用已计算的进程日志设置；失败阻止后续 ML/缓存步骤。
type WorkerLoggingConfiguration interface {
	ConfigureWorkerLogging(ctx context.Context, settings domain.WorkerLogSettings) error
}

// WorkerQueueConcurrency 在 ctx 下更新单队列并发；禁用/未装配队列由队列适配器保留原跳过/诊断语义。
type WorkerQueueConcurrency interface {
	SetWorkerQueueConcurrency(ctx context.Context, queue string, concurrency int) error
}
