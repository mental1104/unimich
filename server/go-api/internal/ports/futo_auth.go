package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoAuthStore 只读安装会话密钥，保存默认云配置及读取实际仓库；不生成或旋转已有安装身份。
type FutoAuthStore interface {
	FutoBackend(context.Context, string) (*domain.FutoBackendRecord, error)
	FutoRepository(context.Context, string) (*domain.FutoRepositoryRecord, error)
	FutoRepositories(context.Context) ([]domain.FutoRepositoryRecord, error)
	// UpsertFutoCloudBackend 将 configuration 原样写到固定云后端；不删除其他后端。
	UpsertFutoCloudBackend(ctx context.Context, configuration json.RawMessage) error
	// FutoSessionSecret 读取原 session-secret JSON，不输出或新建秘密。
	FutoSessionSecret(ctx context.Context) (json.RawMessage, error)
}

// FutoAuthProvider 执行原云登录/身份/票据协议；所有凭据只经 HTTP 头或内存 DTO 传递。
type FutoAuthProvider interface {
	AuthEndpoint(context.Context) (string, error)
	// DeviceAuthorize/DevicePoll 不携带已连接后端 cookie；identity 为独立会话身份轮询。
	DeviceAuthorize(ctx context.Context, endpoint string) (json.RawMessage, error)
	DevicePoll(ctx context.Context, endpoint, code, name string, identity bool) (json.RawMessage, error)
	CloudIdentity(ctx context.Context, endpoint string, token json.RawMessage) (json.RawMessage, error)
	AdoptRepositories(ctx context.Context, endpoint string, token, connection json.RawMessage, ids []string) error
	AuthTicket(ctx context.Context, configuration domain.FutoBackendConfiguration, action, remoteID string) (json.RawMessage, error)
}

// FutoSessionVerifier 对原对称 JWT 做签名/subject/时间校验；不存储 token 或改变签名密钥。
type FutoSessionVerifier interface {
	Verify(ctx context.Context, token string, secret json.RawMessage, subject json.RawMessage) bool
}

// FutoAuthEvents 保留登录连接的专有事件字段顺序；与本地后端创建的原事件顺序不同。
type FutoAuthEvents interface{ CloudBackendConnected(context.Context) error }
