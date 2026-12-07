package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"golang.org/x/crypto/bcrypt"
	"strings"
	"time"
)

// Identity 编排身份与会话用例；存储通过接口注入，不持有 HTTP 或数据库实现对象。
type Identity struct {
	directory ports.UserDirectoryPolicy
	events    ports.ClientEvents
	store     ports.IdentityStore
	jobs      ports.BackgroundJobs
}

// Registration 是账号创建用例输入；QuotaSize 以字节计，nil 表示不限额。
type Registration struct {
	AvatarColor                 *string
	Email, Name, Password       string
	Admin, ShouldChangePassword bool
	QuotaSize                   *int64
	StorageLabel                *string
}

// LoginResult 包含已验证用户和一次性返回的原始 token，传输层必须排除用户密码哈希。
type LoginResult struct {
	User      domain.User
	Token     string
	Onboarded bool
}

// NewIdentity 注入 store/jobs/events/directory；连接归装配层所有，directory 每次读取实际公开策略。
func NewIdentity(store ports.IdentityStore, jobs ports.BackgroundJobs, events ports.ClientEvents, directory ports.UserDirectoryPolicy) *Identity {
	return &Identity{store: store, jobs: jobs, events: events, directory: directory}
}

// fault 创建稳定业务错误；kind 为协议无关类别，message 为允许返回客户端的消息。
func fault(kind domain.FaultKind, message string) error {
	return &domain.Fault{Kind: kind, Message: message}
}

// secret 生成与既有服务同格式的随机 token，并返回 SHA-256 摘要；原文只交还调用者一次。
func secret() (string, []byte, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", nil, err
	}
	token := strings.NewReplacer("+", "", "/", "", "=", "").Replace(base64.StdEncoding.EncodeToString(bytes))
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

// passwordBytes 按既有 bcrypt 的 72 字节上限处理 password，避免 Go 与 Node 对长密码行为不同。
func passwordBytes(password string) []byte {
	value := []byte(password)
	if len(value) > 72 {
		return value[:72]
	}
	return value
}

// register 以 ctx 执行账号创建；firstAdmin 触发首次管理员检查，其他调用必须由已授权管理用例进入。
// r 是校验后的注册输入，返回持久化用户；密码只以 bcrypt 哈希保存。
func (s *Identity) register(ctx context.Context, r Registration, firstAdmin bool) (domain.User, error) {
	if r.QuotaSize != nil && (*r.QuotaSize < 0 || *r.QuotaSize > 9007199254740991) {
		return domain.User{}, fault(domain.Invalid, "Validation failed")
	}
	if _, err := s.store.UserByEmail(ctx, r.Email); err == nil {
		return domain.User{}, fault(domain.Invalid, "Email is not available")
	} else if !errors.Is(err, ports.ErrNotFound) {
		return domain.User{}, err
	}
	// 原createUser仅对非空password执行bcrypt；显式空密码保留空列，后续登录仍会被bcrypt校验拒绝。
	var hash []byte
	if r.Password != "" {
		var err error
		hash, err = bcrypt.GenerateFromPassword(passwordBytes(r.Password), 10)
		if err != nil {
			return domain.User{}, err
		}
	}
	return s.store.CreateUser(ctx, domain.NewUser{AvatarColor: r.AvatarColor, Email: r.Email, Name: r.Name, Password: string(hash), Admin: r.Admin, ShouldChangePassword: r.ShouldChangePassword, QuotaSize: r.QuotaSize, StorageLabel: r.StorageLabel}, firstAdmin)
}

// SignUpAdmin 只接受公开注册 input 的邮箱、姓名与密码，其余管理属性使用既有固定默认值。
// ctx 控制事务等待，首次注册唯一性由存储层锁保护；返回新建管理员或明确业务错误。
func (s *Identity) SignUpAdmin(ctx context.Context, input Registration) (domain.User, error) {
	label := "admin"
	return s.register(ctx, Registration{Email: input.Email, Name: input.Name, Password: input.Password, Admin: true, ShouldChangePassword: true, StorageLabel: &label}, true)
}

// Login 校验 email/password 后创建真实会话；deviceOS/deviceType 为客户端描述，ctx 控制全部数据库等待。
// 不存在的用户仍执行 bcrypt，避免只根据账号是否存在产生明显的验证时序差异。
func (s *Identity) Login(ctx context.Context, email, password, deviceOS, deviceType string) (LoginResult, error) {
	user, err := s.store.UserByEmail(ctx, email)
	if err != nil && !errors.Is(err, ports.ErrNotFound) {
		return LoginResult{}, err
	}
	hash := "$2b$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZabcde"
	if user.Password != nil {
		hash = *user.Password
	}
	valid := bcrypt.CompareHashAndPassword([]byte(hash), passwordBytes(password)) == nil
	if err != nil || user.Password == nil || !valid {
		return LoginResult{}, fault(domain.Unauthenticated, "Incorrect email or password")
	}
	token, sum, err := secret()
	if err != nil {
		return LoginResult{}, err
	}
	if _, err = s.store.CreateSession(ctx, user.ID, sum, deviceOS, deviceType); err != nil {
		return LoginResult{}, err
	}
	metadata, err := s.store.UserMetadata(ctx, user.ID)
	if err != nil {
		return LoginResult{}, err
	}
	onboarded := false
	for _, item := range metadata {
		if item.Key == "onboarding" {
			var value struct {
				IsOnboarded bool `json:"isOnboarded"`
			}
			if err = json.Unmarshal(item.Value, &value); err != nil {
				return LoginResult{}, err
			}
			onboarded = value.IsOnboarded
		}
	}
	return LoginResult{User: user, Token: token, Onboarded: onboarded}, nil
}

// Authenticate 从 sessionToken 或 apiKey 解析真实持久化身份，sessionToken 优先，ctx 取消中止查询。
func (s *Identity) Authenticate(ctx context.Context, sessionToken, apiKey string) (domain.Actor, error) {
	var actor domain.Actor
	if sessionToken != "" {
		sum := sha256.Sum256([]byte(sessionToken))
		session, err := s.store.SessionByHash(ctx, sum[:])
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return actor, fault(domain.Unauthenticated, "Invalid user token")
			}
			return actor, err
		}
		actor.Session = &session
		actor.User, err = s.store.UserByID(ctx, session.UserID)
		if errors.Is(err, ports.ErrNotFound) {
			err = fault(domain.Unauthenticated, "Invalid user token")
		}
		if err == nil && session.PINExpiresAt != nil {
			now := time.Now()
			until := now.Add(5 * time.Minute)
			if session.PINExpiresAt.After(now) && until.After(*session.PINExpiresAt) {
				if _, e := s.store.SessionPINExpiry(ctx, actor.User.ID, session.ID, &until); e != nil {
					return actor, e
				}
				session.PINExpiresAt = &until
			}
		}
		return actor, err
	}
	if apiKey != "" {
		sum := sha256.Sum256([]byte(apiKey))
		key, err := s.store.APIKeyByHash(ctx, sum[:])
		if err != nil {
			if errors.Is(err, ports.ErrNotFound) {
				return actor, fault(domain.Unauthenticated, "Invalid API key")
			}
			return actor, err
		}
		actor.Key = &key
		actor.User, err = s.store.UserByID(ctx, key.UserID)
		if errors.Is(err, ports.ErrNotFound) {
			err = fault(domain.Unauthenticated, "Invalid API key")
		}
		return actor, err
	}
	return actor, fault(domain.Unauthenticated, "Authentication required")
}

// Authorize 检查 actor 的管理员和密钥权限；permission 为空表示该操作无需额外密钥作用域。
func (s *Identity) Authorize(actor domain.Actor, permission string, admin bool) error {
	if admin && !actor.User.IsAdmin {
		return fault(domain.Forbidden, "Forbidden")
	}
	if actor.Key != nil && permission != "" && !granted(actor.Key.Permissions, permission) {
		return fault(domain.Forbidden, "Missing required permission: "+permission)
	}
	return nil
}

// granted 检查 current 是否授予 requested；all 按既有服务表示全部权限。
func granted(current []string, requested string) bool {
	for _, p := range current {
		if p == "all" || p == requested {
			return true
		}
	}
	return false
}

// Logout 删除 actor 当前会话；API Key 身份没有会话，因此不撤销密钥，ctx 控制持久化等待。
func (s *Identity) Logout(ctx context.Context, actor domain.Actor) error {
	if actor.Session != nil {
		if e := s.store.DeleteSession(ctx, actor.Session.ID); e != nil {
			return e
		}
		s.events.SessionDeleted(ctx, actor.Session.ID)
		return nil
	}
	return nil
}

// ChangePassword 核对 actor 的旧密码 old，保存 next 并撤销其他会话；返回更新后用户。
// ctx 控制数据库等待；密码写入与其他会话撤销在一个事务中提交。
func (s *Identity) ChangePassword(ctx context.Context, actor domain.Actor, old, next string) (domain.User, error) {
	if err := s.Authorize(actor, "auth.changePassword", false); err != nil {
		return domain.User{}, err
	}
	if actor.User.Password == nil || bcrypt.CompareHashAndPassword([]byte(*actor.User.Password), passwordBytes(old)) != nil {
		return domain.User{}, fault(domain.Invalid, "Wrong password")
	}
	hash, err := bcrypt.GenerateFromPassword(passwordBytes(next), 10)
	if err != nil {
		return domain.User{}, err
	}
	current := "00000000-0000-0000-0000-000000000000"
	if actor.Session != nil {
		current = actor.Session.ID
	}
	return s.store.ChangePassword(ctx, actor.User.ID, string(hash), current)
}

// CreateKey 为 actor 创建 name/permissions 范围的密钥，返回元数据和仅本次可读取的原始凭据。
// ctx 控制数据库等待；密钥调用者不能授予自身没有的权限。
func (s *Identity) CreateKey(ctx context.Context, actor domain.Actor, name string, permissions []string) (domain.APIKey, string, error) {
	if err := s.Authorize(actor, "apiKey.create", false); err != nil {
		return domain.APIKey{}, "", err
	}
	if len(permissions) == 0 {
		return domain.APIKey{}, "", fault(domain.Invalid, "Validation failed")
	}
	if !validPermissions(permissions) {
		return domain.APIKey{}, "", fault(domain.Invalid, "Validation failed")
	}
	if actor.Key != nil {
		for _, p := range permissions {
			if !granted(actor.Key.Permissions, p) {
				return domain.APIKey{}, "", fault(domain.Invalid, "Cannot grant permissions you do not have")
			}
		}
	}
	if name == "" {
		name = "API Key"
	}
	token, sum, err := secret()
	if err != nil {
		return domain.APIKey{}, "", err
	}
	key, err := s.store.CreateAPIKey(ctx, actor.User.ID, name, sum, permissions)
	return key, token, err
}

// RotateKey 为 actor 拥有的 id 更换凭据，保留名称及权限，旧摘要在数据库更新后立即失效。
// ctx 控制持久化等待；返回元数据和仅本次可读的原始凭据。
func (s *Identity) RotateKey(ctx context.Context, actor domain.Actor, id string) (domain.APIKey, string, error) {
	if err := s.Authorize(actor, "apiKey.rotate", false); err != nil {
		return domain.APIKey{}, "", err
	}
	key, err := s.store.APIKey(ctx, actor.User.ID, id)
	if errors.Is(err, ports.ErrNotFound) {
		// 原rotate使用findOrFail并再次追加not found；保持该入口既有错误正文，不影响其他Key入口。
		err = fault(domain.Invalid, "API Key not found not found")
	}
	if err != nil {
		return key, "", err
	}
	if actor.Key != nil {
		for _, p := range key.Permissions {
			if !granted(actor.Key.Permissions, p) {
				return key, "", fault(domain.Invalid, "Cannot rotate an API Key with permissions you do not have")
			}
		}
	}
	token, sum, err := secret()
	if err != nil {
		return key, "", err
	}
	key, err = s.store.UpdateAPIKey(ctx, actor.User.ID, id, domain.APIKeyPatch{Hash: sum})
	return key, token, err
}
