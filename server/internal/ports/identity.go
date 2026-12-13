package ports

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
)

// ErrNotFound 表示账号作用域内没有对象；适配器统一转换数据库的无行结果。
var ErrNotFound = errors.New("record not found")

// UserDirectoryPolicy 每次读取用户目录公开策略；ctx 取消必须传播到配置来源。
type UserDirectoryPolicy interface {
	// PublicUsersEnabled 返回当前配置，不缓存用户可见性；读取失败时不扩大目录权限。
	PublicUsersEnabled(ctx context.Context) (bool, error)
}

// IdentityStore 定义身份用例的最小持久化能力；所有 ctx 取消都必须向数据库传播。
// 方法返回独立领域值及错误；除非特别说明，写入成功返回 nil 错误。
type IdentityStore interface {
	BrowseSnapshot(context.Context, string, string) (map[string]string, error)
	MergeBrowseSnapshot(context.Context, string, string, map[string]string, bool) error
	UserStateStore
	// UnlinkAllOAuthAccounts 在 ctx 下清空全部用户的 OAuth ID，包括已软删用户；不撤销已有会话。
	UnlinkAllOAuthAccounts(ctx context.Context) error
	// HasAdmin 返回是否已有未删除的管理员，不改变数据库。
	HasAdmin(ctx context.Context) (bool, error)
	// CreateUser 写入已验证的 user；firstAdmin 为真时在事务锁下检查首次注册，防止并发多管理员。
	CreateUser(ctx context.Context, user domain.NewUser, firstAdmin bool) (domain.User, error)
	// UserByEmail 只返回未删除的精确 email 账号；无结果返回 ErrNotFound。
	UserByEmail(ctx context.Context, email string) (domain.User, error)
	// UserByID 只返回未删除的 id 账号；无结果返回 ErrNotFound。
	UserByID(ctx context.Context, id string) (domain.User, error)
	// ListUsers 返回未删除账号，空结果必须是非 nil 的空列表。
	ListUsers(ctx context.Context) ([]domain.User, error)
	// UpdateUser 按 id 应用 patch；nil 字段保持不变，无对象返回 ErrNotFound。
	UpdateUser(ctx context.Context, id string, patch domain.UserPatch) (domain.User, error)
	// ChangePassword 原子保存 userID 的 passwordHash 并撤销 currentID 之外的会话，返回更新用户。
	ChangePassword(ctx context.Context, userID, passwordHash, currentID string) (domain.User, error)
	// CreateSession 为 userID 保存 hash；deviceOS/deviceType 为客户端信息，返回新建会话。
	CreateSession(ctx context.Context, userID string, hash []byte, deviceOS, deviceType string) (domain.Session, error)
	// SessionByHash 返回未过期会话；hash 为 SHA-256 摘要，无结果返回 ErrNotFound。
	SessionByHash(ctx context.Context, hash []byte) (domain.Session, error)
	// DeleteSession 删除精确 id 的会话，重复删除不失败。
	DeleteSession(ctx context.Context, id string) error
	// InvalidateOtherSessions 删除 userID 的其他会话，保留 currentID 对应的登录。
	InvalidateOtherSessions(ctx context.Context, userID, currentID string) error
	// UserMetadata 返回 userID 的全部 metadata，空结果为非 nil 的空列表。
	UserMetadata(ctx context.Context, userID string) ([]domain.Metadata, error)
	// APIKeyByHash 按凭据摘要查找密钥元数据，无结果返回 ErrNotFound。
	APIKeyByHash(ctx context.Context, hash []byte) (domain.APIKey, error)
	// APIKeys 返回 userID 拥有的全部密钥，不包含密钥摘要或原始凭据。
	APIKeys(ctx context.Context, userID string) ([]domain.APIKey, error)
	// APIKey 查询 userID 范围内的 id，无权限与不存在都返回 ErrNotFound。
	APIKey(ctx context.Context, userID, id string) (domain.APIKey, error)
	// CreateAPIKey 保存 userID 的 name、hash 和 permissions，返回不含凭据的元数据。
	CreateAPIKey(ctx context.Context, userID, name string, hash []byte, permissions []string) (domain.APIKey, error)
	// UpdateAPIKey 仅修改 userID 拥有的 id，patch 的 nil 字段保持不变。
	UpdateAPIKey(ctx context.Context, userID, id string, patch domain.APIKeyPatch) (domain.APIKey, error)
	// DeleteAPIKey 删除 userID 拥有的 id，返回是否真正删除一行。
	DeleteAPIKey(ctx context.Context, userID, id string) (bool, error)
}
