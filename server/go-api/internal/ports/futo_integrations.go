package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoIntegrationStore 读取原集成记录并保存原警告标志；不创建备份仓库或任务。
type FutoIntegrationStore interface {
	// FutoImmichIntegration 在 ctx 下返回首条原记录，缺失返回 nil。
	FutoImmichIntegration(ctx context.Context) (*domain.FutoImmichIntegration, error)
	// SaveFutoImmichIntegration 在原单事务内移除其他集成并 upsert 当前配置；不删除旧仓库或计划。
	SaveFutoImmichIntegration(context.Context, domain.FutoImmichIntegration) error
	// IgnoreFutoDatabaseDumpWarning 在 ctx 下覆盖原配置键，保留原幂等写入语义。
	IgnoreFutoDatabaseDumpWarning(ctx context.Context) error
	// FutoScheduleStatus 在 ctx 下读取原计划及有序仓库，缺失返回 nil。
	FutoScheduleStatus(context.Context, string) (*domain.FutoScheduleStatus, error)
	// FutoBackupJobStatus 先取最早活动备份，再取最近历史；不执行或修改任务。
	FutoBackupJobStatus(context.Context, string) (*domain.FutoJobStatus, error)
	// FutoDumpWarningIgnored 读取原键是否存在，不把值中的 isIgnored:false 当作未忽略。
	FutoDumpWarningIgnored(context.Context) (bool, error)
}

// FutoIntegrationEvents 发布原集成 JSON 事件名；只包含公开配置，不能附加后端密钥。
type FutoIntegrationEvents interface {
	IntegrationUpdated(context.Context, domain.FutoIntegrationsConfig) error
}

// FutoResticAvailability 检查实际工具，缺失与执行/解析错误按原版本区别处理。
type FutoResticAvailability interface{ Available(context.Context) bool }

// FutoCloudFeatures 读取固定云后端的真实功能位，只有原严格布尔 true 才启用。
type FutoCloudFeatures interface {
	CloudFeature(context.Context, string) bool
}
