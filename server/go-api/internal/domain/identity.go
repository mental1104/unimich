package domain

import (
	"encoding/json"
	"time"
)

// User 是持久化身份模型；Password 和 PIN 仅供应用层验证，不得直接序列化到 HTTP。
type User struct {
	// License 仅供管理资料 DTO 使用，公开资料映射不得暴露激活码。
	License json.RawMessage
	// ProfileChangedText 仅在原 PG JSON 嵌套查询中提供，保留微秒与数据库偏移格式。
	ProfileChangedText                                        string
	ID, Email, Name, ClusterGroupID, ProfileImagePath, Status string
	Password, PIN, StorageLabel, AvatarColor, OAuthID         *string
	IsAdmin, ShouldChangePassword                             bool
	CreatedAt, UpdatedAt, ProfileChangedAt                    time.Time
	DeletedAt                                                 *time.Time
	QuotaSize                                                 *int64
	QuotaUsage                                                int64
}

// NewUser 表示已经验证的创建请求，Password 为 bcrypt 哈希，QuotaSize 以字节计。
type NewUser struct {
	AvatarColor                 *string
	Email, Name, Password       string
	Admin, ShouldChangePassword bool
	StorageLabel                *string
	QuotaSize                   *int64
}

// UserPatch 只包含已明确指定的资料更新；nil 表示保持原值，密码已经过哈希。
type UserPatch struct {
	Name, Email, Password                             *string
	ShouldChangePassword                              *bool
	AvatarColor                                       *string
	SetAvatarColor                                    bool
	Admin                                             *bool
	PIN, StorageLabel                                 *string
	QuotaSize                                         *int64
	SetPIN, SetStorageLabel, SetQuota, SyncQuotaUsage bool
}

// Session 表示数据库会话和到期时间；不保留可以直接使用的原始登录 token。
type Session struct {
	ID, UserID, DeviceOS, DeviceType string
	CreatedAt, UpdatedAt             time.Time
	ExpiresAt, PINExpiresAt          *time.Time
	AppVersion                       *string
	PendingSyncReset                 bool
}

// APIKey 是账号范围的密钥元数据，Hash 只在凭据写入或查找边界使用。
type APIKey struct {
	ID, UserID, Name     string
	Permissions          []string
	CreatedAt, UpdatedAt time.Time
}

// APIKeyPatch 的 nil 字段保持原值；Hash 为 SHA-256 摘要，Permissions 不允许空列表。
type APIKeyPatch struct {
	Name        *string
	Hash        []byte
	Permissions []string
}

// Actor 是通过认证得到的用户和唯一认证来源；分享不能继承用户会话或 API Key 的整库权限。
type Actor struct {
	SharedLink *SharedLink
	User       User
	Session    *Session
	Key        *APIKey
}

// Metadata 保留现有用户 metadata 的键与 JSON 值，具体业务键在对应应用用例中验证。
type Metadata struct {
	Key   string
	Value json.RawMessage
}

// FaultKind 表示业务错误类别，由传输层映射协议状态，不向领域层引入 HTTP 依赖。
type FaultKind int

const (
	Invalid FaultKind = iota
	Unauthenticated
	Forbidden
	Missing
	TooLarge
	GatewayTimeout
	Unavailable
	// Internal 保留已知操作的原 500 文案，不暴露底层 SQL 错误。
	Internal
	// Conflict 保留原唯一名称冲突的 409 语义。
	Conflict
)

// Fault 保留客户端可见的稳定错误消息；底层数据库错误不能直接放进 Message。
type Fault struct {
	Kind    FaultKind
	Message string
}

// Error 返回稳定的错误消息，不包含凭据、SQL 参数或数据库连接信息。
func (f *Fault) Error() string { return f.Message }
