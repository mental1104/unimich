package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Passkeys 迁移当前原版可用的凭据管理和禁用行为，不为重构引入新的启用开关或另一个产品状态。
type Passkeys struct {
	store  ports.PasskeyStore
	config *ServerInfo
}

// NewPasskeys 注入原凭据存储和配置读取；不装配原基线无法启用的 WebAuthn 注册/认证实现。
func NewPasskeys(store ports.PasskeyStore, config *ServerInfo) *Passkeys {
	return &Passkeys{store: store, config: config}
}

// disabledCeremony 保留原 getConfig(withCache:false) 的读取错误和强制关闭策略；它不是供将来启用的占位成功入口。
// 原 utils/config.ts 无条件设置 passkey.enabled=false，ServerInfo.Configuration 已保留该规则。
func (s *Passkeys) disabledCeremony(ctx context.Context) error {
	if _, e := s.config.Configuration(ctx, "admin", false); e != nil {
		return e
	}
	return fault(domain.Invalid, "Passkeys are disabled")
}

// RegistrationStart 先执行原 session-only 检查，再执行原始强制禁用门禁，不创建挑战。
func (s *Passkeys) RegistrationStart(ctx context.Context, actor domain.Actor) error {
	if actor.Session == nil {
		return fault(domain.Invalid, "This endpoint can only be used with a session token")
	}
	return s.disabledCeremony(ctx)
}

// RegistrationFinish 保留与 start 相同的原校验顺序；DTO 验证在 HTTP 层先执行，任何响应都不会写入凭据。
func (s *Passkeys) RegistrationFinish(ctx context.Context, actor domain.Actor) error {
	if actor.Session == nil {
		return fault(domain.Invalid, "This endpoint can only be used with a session token")
	}
	return s.disabledCeremony(ctx)
}

// Authentication 在 ctx 下执行原认证 start/finish 的强制禁用行为，不查找凭据、消费挑战或创建登录会话。
func (s *Passkeys) Authentication(ctx context.Context) error { return s.disabledCeremony(ctx) }

// List 限定 ctx/actor 的 owner，功能禁用不影响原已保存凭据的管理。
func (s *Passkeys) List(ctx context.Context, actor domain.Actor, id *string) ([]domain.Passkey, error) {
	return s.store.Passkeys(ctx, actor.User.ID, id)
}

// Get 在 ctx 下保留原 owner 门禁，缺失/跨用户返回原访问错误，管理员不隐式可读他人凭据。
func (s *Passkeys) Get(ctx context.Context, actor domain.Actor, id, permission string) (domain.Passkey, error) {
	row, e := s.store.Passkey(ctx, id)
	if errors.Is(e, ports.ErrNotFound) || e == nil && (row.UserID != actor.User.ID || actor.SharedLink != nil) {
		return domain.Passkey{}, fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return row, e
}

// Rename 在 ctx 下检查 actor 对 id 的原更新权限，再写入显式 nullable name。
func (s *Passkeys) Rename(ctx context.Context, actor domain.Actor, id string, name *string) (domain.Passkey, error) {
	if _, e := s.Get(ctx, actor, id, "passkey.update"); e != nil {
		return domain.Passkey{}, e
	}
	return s.store.RenamePasskey(ctx, id, name)
}

// Delete 在 ctx 下检查 actor 对 id 的原删除权限，不撤销已有会话或批量删除其他凭据。
func (s *Passkeys) Delete(ctx context.Context, actor domain.Actor, id string) error {
	if _, e := s.Get(ctx, actor, id, "passkey.delete"); e != nil {
		return e
	}
	return s.store.DeletePasskey(ctx, id)
}

// WellKnown 保留原已缓存配置始终禁用的公开 404；没有返回虚假的可用 RP 或更改安装标识。
func (s *Passkeys) WellKnown(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return fault(domain.Missing, "Not Found")
}
