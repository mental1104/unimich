package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoBackendStore 按原表保存后端，遥测读取严格限定原开关键和固定云后端 ID。
type FutoBackendStore interface {
	// FutoBackends 在 ctx 下读取原无排序后端行，错误传播，不把失败伪装成空列表。
	FutoBackends(context.Context) ([]domain.FutoBackendRecord, error)
	// CreateFutoLocalBackend 在 ctx 下原样保存 path，返回已提交行或数据库错误，不访问该路径。
	CreateFutoLocalBackend(context.Context, string) (domain.FutoBackendRecord, error)
	// FutoTelemetryBackend 返回原 opt-in 固定云配置，未启用/未配置时为 nil，读取失败返回错误。
	FutoTelemetryBackend(context.Context) (json.RawMessage, error)
	// FutoForcedTelemetryBackend 仅供显式错误上报读取固定云配置，不要求 telemetry 行存在。
	FutoForcedTelemetryBackend(context.Context) (json.RawMessage, error)
}

// FutoBackendProvider 负责真实云在线探测和原 opt-in 创建遥测，不把网络失败伪装成在线。
type FutoBackendProvider interface {
	// Online 在 ctx 下真实探测 configuration，nil 表示原 SDK 成功，非 nil 是客户端可见错误 JSON。
	Online(context.Context, domain.FutoBackendConfiguration) json.RawMessage
	// CreatedBackend 异步处理已提交 id 的原 opt-in 遥测，失败不改变 HTTP 创建结果。
	CreatedBackend(string)
}

// FutoBackendEvents 发布已提交后端的原 FUTO BackendCreate 事件，不与普通照片事件通道混用。
type FutoBackendEvents interface {
	// BackendCreated 在 ctx 下向已鉴权管理员发布 backend，不把提供方凭据加入事件。
	BackendCreated(context.Context, domain.FutoBackend) error
}
