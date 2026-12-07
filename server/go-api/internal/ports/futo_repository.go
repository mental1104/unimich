package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoRepositoryStore 访问原仓库、路径、统计及加密配置，不在读取时生成或替换主密钥。
type FutoRepositoryStore interface {
	FutoBackendStore
	// FutoBackend 在 ctx 下查询原 UUID 列，缺失返回 nil，非法 UUID 保留数据库错误。
	FutoBackend(context.Context, string) (*domain.FutoBackendRecord, error)
	// FutoRepositories 返回原无排序仓库列表，故障不能冒充空结果。
	FutoRepositories(context.Context) ([]domain.FutoRepositoryRecord, error)
	// FutoRepository 返回本地 id 的行，缺失返回 nil。
	FutoRepository(context.Context, string) (*domain.FutoRepositoryRecord, error)
	// CreateFutoRepository 保存已成功初始化的仓库行，路径后续逐项写入，保持原非原子顺序。
	CreateFutoRepository(context.Context, domain.FutoRepositoryRecord) error
	// UpdateFutoRepositoryName 更新已确认远端名称和放置；retention 缺失时保留原值。
	UpdateFutoRepositoryName(context.Context, domain.FutoRepositoryRecord, json.RawMessage) error
	// ReconfigureFutoRepository 只更新远端身份、名称、后端及放置，保留本地路径、统计、计划和保留策略。
	ReconfigureFutoRepository(context.Context, domain.FutoRepositoryRecord) error
	// DeleteFutoRepository 在同一事务内先删任务再删本地登记；不删除远端目录或快照。
	DeleteFutoRepository(context.Context, string) error
	// FutoRepositoryPaths 返回原路径顺序。
	FutoRepositoryPaths(context.Context) ([]domain.FutoRepositoryPaths, error)
	// FutoLocalRepositoryPaths 在 ctx 下只读取指定本地仓库路径，不查询其他仓库配置。
	FutoLocalRepositoryPaths(context.Context, string) ([]string, error)
	// AddFutoRepositoryPath 原样插入路径，重复值保留原唯一约束错误。
	AddFutoRepositoryPath(context.Context, string, string) error
	// DeleteFutoRepositoryPath 精确移除指定仓库路径。
	DeleteFutoRepositoryPath(context.Context, string, string) error
	// FutoRepositoryMetrics 返回已有原统计，不伪造备份完成状态。
	FutoRepositoryMetrics(context.Context) ([]domain.FutoRepositoryMetric, error)
	// FutoLocalRepositoryMetric 在 ctx 下读取本仓库统计；无行使用原 sizeBytes:0，查询故障仍失败。
	FutoLocalRepositoryMetric(context.Context, string) (json.RawMessage, error)
	// FutoMasterKey 读取原主密钥十六进制字符串，只能交给原派生算法，不进入日志或响应。
	FutoMasterKey(context.Context) (string, error)
}

// FutoRepositoryBackend 执行原后端文件/提供方协议；S3 原未实现的方法保留失败。
type FutoRepositoryBackend interface {
	// CreateRepository 在 ctx 下创建真实远端目录/仓库元信息，尚不初始化 Restic。
	CreateRepository(context.Context, domain.FutoBackendConfiguration, domain.FutoRepositoryUpdate) (domain.FutoRemoteRepository, error)
	// ReadRepository 在 ctx 下读取实际远端目录或提供方记录。
	ReadRepository(context.Context, domain.FutoBackendConfiguration, string) (domain.FutoRemoteRepository, error)
	// ListRepositories 在 ctx 下列出真实远端目录或提供方记录。
	ListRepositories(context.Context, domain.FutoBackendConfiguration) ([]domain.FutoRemoteRepository, error)
	// UpdateRepository 保持原 name/worm 语义；local worm 不落盘，与原版一致。
	UpdateRepository(context.Context, domain.FutoBackendConfiguration, string, domain.FutoRepositoryUpdate) (domain.FutoRemoteRepository, error)
	// RepositoryEndpoint 返回原本地路径、S3 URL 或实际云 Restic URL，不输出给用户。
	RepositoryEndpoint(context.Context, domain.FutoBackendConfiguration, string) (string, error)
	// RepositoryTelemetry 仅在原 opt-in 条件下异步发送 summary/data；失败不回滚业务。
	RepositoryTelemetry(string, map[string]any)
}

// FutoResticInitialization 调用真实工具初始化加密仓库，不能以保存本地行替代。
type FutoResticInitialization interface {
	// Init 在 ctx 取消时终止子进程，password 为原 HKDF 结果的 hex，只通过环境传递。
	Init(context.Context, string, string, domain.FutoPlacement) error
}

// FutoRepositoryEvents 沿用原 JSON 事件名和零参数，JSON 是已提交的公开仓库投影。
type FutoRepositoryEvents interface {
	// RepositoryEvent 在 ctx 下广播 kind/id/public，绝不包含密钥、内部配置或凭据。
	RepositoryEvent(context.Context, string, string, json.RawMessage) error
}
