package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// OAuthProvider 负责公开 OIDC 协议与密码学验证，禁止用预制资料或本地假令牌替代实际提供方交换。
type OAuthProvider interface {
	// Picture 在ctx取消前读取已验证声明中的公开头像；下载不附带OIDC令牌，不按OIDC端点配置限制HTTP图片。
	Picture(ctx context.Context, url string) ([]byte, error)
	// Authorize 在 ctx 下发现 config 的提供方并为 input 生成原 state/PKCE 授权链接。
	Authorize(ctx context.Context, config domain.OAuthConfig, input domain.OAuthAuthorizeInput) (domain.OAuthAuthorization, error)
	// Profile 在 ctx 下验证回调状态、交换 code、按原规则校验端点 JWT 声明并在需要时读取 userinfo。
	Profile(ctx context.Context, config domain.OAuthConfig, input domain.OAuthCallbackInput) (domain.OAuthProviderProfile, error)
	// LogoutClaims 验证 raw 退出令牌的签名、issuer、audience、2 分钟时效与原事件/nonce 规则。
	LogoutClaims(ctx context.Context, config domain.OAuthConfig, raw string) (domain.OAuthLogoutClaims, error)
	// LogoutEndpoint 从实际发现配置返回可选退出地址，读取错误不伪造默认提供方地址。
	LogoutEndpoint(ctx context.Context, config domain.OAuthConfig) (string, error)
}

// OAuthStore 仅提供原账号关联和会话操作；既有用户资料仍由 IdentityStore 处理。
type OAuthStore interface {
	// UserByOAuthSubject 在 ctx 下查有效账号的精确 subject，不存在返回 ErrNotFound。
	UserByOAuthSubject(ctx context.Context, subject string) (domain.User, error)
	// SetOAuthSubject 更新 userID 的关联，nil 表示解除；不修改其他用户的关联。
	SetOAuthSubject(ctx context.Context, userID string, subject *string) (domain.User, error)
	// CreateOAuthUser 在 ctx 下按原分阶段群组/用户写入创建无密码账号，返回真实用户。
	CreateOAuthUser(ctx context.Context, input domain.OAuthNewUser) (domain.User, error)
	// CreateOAuthSession 在 ctx 下保存真实会话，provider token 不得输出到运行日志。
	CreateOAuthSession(ctx context.Context, input domain.OAuthSessionInput) (domain.Session, error)
	// SetSessionOAuth 只更新 sessionID 的提供方关联；nil 分别清空 sid/token。
	SetSessionOAuth(ctx context.Context, sessionID string, sid, idToken *string) error
	// InvalidateOAuthSessions 在 ctx 下按 subject/sid 的原 AND/单条件删除，返回真实被删除会话 IDs。
	InvalidateOAuthSessions(ctx context.Context, subject, sid string) ([]string, error)
	// OAuthSessionToken 返回 id 的已有提供方 ID token，用于原前通道退出；缺失返回 nil。
	OAuthSessionToken(ctx context.Context, id string) (*string, error)
}
