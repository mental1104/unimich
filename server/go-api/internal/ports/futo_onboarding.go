package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoOnboardingStore 只处理原引导配置键，不触碰媒体、仓库元信息或现有快照；密钥永不进入日志。
type FutoOnboardingStore interface {
	// FutoBackend 在 ctx 下读取默认云后端；缺失返回 nil，不触发云网络请求。
	FutoBackend(context.Context, string) (*domain.FutoBackendRecord, error)
	// FutoBackends 返回原后端配置供本地类型检查；不执行在线检查。
	FutoBackends(context.Context) ([]domain.FutoBackendRecord, error)
	// FutoRepositories 返回本地仓库行；有行即表示已配置备份，不要求完成备份。
	FutoRepositories(context.Context) ([]domain.FutoRepositoryRecord, error)
	// FutoSchedules 返回已保存计划，包括暂停计划。
	FutoSchedules(context.Context) ([]domain.FutoScheduleStatus, error)
	// HasFutoOnboardingConfig 在 ctx 下只判断 key 是否有行，不读取其值。
	HasFutoOnboardingConfig(context.Context, domain.FutoOnboardingKey) (bool, error)
	// FutoOnboardingRestoreJob 返回活动恢复点，或等待继续时最新成功任务；无匹配返回空字符串。
	FutoOnboardingRestoreJob(context.Context) (string, error)
	// FutoOnboardingConfig 在 ctx 下读取 key 的原 JSON；缺失返回 nil，JSON null 必须保留以区分原语义。
	FutoOnboardingConfig(context.Context, domain.FutoOnboardingKey) (json.RawMessage, error)
	// SetFutoOnboardingConfig 在 ctx 下覆盖原 key 的 value；不合并其他字段或修改安装身份。
	SetFutoOnboardingConfig(context.Context, domain.FutoOnboardingKey, json.RawMessage) error
	// DeleteFutoOnboardingConfig 在 ctx 下仅删除指定原键；缺失时幂等成功。
	DeleteFutoOnboardingConfig(context.Context, domain.FutoOnboardingKey) error
}

// FutoOnboardingTelemetry 复用原 opt-in 结构化遥测；失败不得回滚用户已经保存的同意。
type FutoOnboardingTelemetry interface{ RepositoryTelemetry(string, map[string]any) }

// FutoBootstrapTelemetry 只增加用户主动请求的启动错误上报；普通遥测仍保留原 opt-in 门禁。
type FutoBootstrapTelemetry interface {
	FutoOnboardingTelemetry
	// BootstrapErrorTelemetry 异步发送本代真实错误；nil 表示尚无错误，不能虚构 JS 堆栈。
	BootstrapErrorTelemetry(*domain.FutoBootstrapError)
}
