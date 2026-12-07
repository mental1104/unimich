package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ServerInfoStore 只读原服务的全局元数据/版本/统计；所有查询随 ctx 取消。
type ServerInfoStore interface {
	// SaveAdminOnboarding 在 ctx 下只替换管理员引导键；不修改其他系统元数据。
	SaveAdminOnboarding(ctx context.Context, value bool) error
	// SaveServerConfig 用 ctx 保存已校验的 JSON 差异，不修改其他键。
	SaveServerConfig(ctx context.Context, value json.RawMessage) error
	// ServerMetadata 读取 key 的 JSON 值，缺失返回 nil，不把凭据写入日志。
	ServerMetadata(ctx context.Context, key string) (json.RawMessage, error)
	// ServerVersions 返回按创建时间降序的完整历史。
	ServerVersions(ctx context.Context) ([]domain.VersionRecord, error)
	// ServerUsersUsage 返回按用户创建时间升序的统计，包含删除中的用户。
	ServerUsersUsage(ctx context.Context) ([]domain.ServerUserUsage, error)
	// HasAdmin 查询 ctx 下的管理员存在性，用于初始化状态。
	HasAdmin(ctx context.Context) (bool, error)
}

// ServerDisk 读取媒体库的真实文件系统空间，不扫描或修改媒体。
type ServerDisk interface {
	ServerDiskUsage(ctx context.Context) (domain.DiskUsage, error)
}

// ServerVersionReader 独立核验本镜像构建依赖；不存在或无法核验的组件返回空版本，不影响关于页面可用性。
type ServerVersionReader interface {
	// ReadServerVersions 在ctx有效时核对本地组件，返回原生工具版本，不发网络请求或执行媒体任务。
	ReadServerVersions(ctx context.Context) domain.ServerToolVersions
}

// ServerConfigFile 在 ctx 有效时读取显式配置文件，返回 JSON 对象；nil 实现表示改读数据库。
type ServerConfigFile interface {
	ReadServerConfig(ctx context.Context) (json.RawMessage, error)
}

// ServerConfigEvents 验证外部配置依赖并通知现有 worker；发布是原 pubsub 语义，不保证离线接收。
type ServerConfigEvents interface {
	// VerifySMTP 在 ctx 内校验 transport 的连接/认证，不发送邮件。
	VerifySMTP(ctx context.Context, transport map[string]any) error
	// ConfigUpdated 在持久化后广播 old/new 的完整配置，不记录内容或凭据；失败不回滚已保存行。
	ConfigUpdated(ctx context.Context, oldConfig, newConfig map[string]any) error
}
