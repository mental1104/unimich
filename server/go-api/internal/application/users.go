package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"golang.org/x/crypto/bcrypt"
)

// ProfileChange 是用户明确提交的资料变更；Password 为尚未哈希的输入，AvatarColor 可显式清空。
type ProfileChange struct {
	Name, Email, Password *string
	AvatarColor           *string
	SetAvatarColor        bool
}

// AdminUserChange 保存管理端明确提交的字段，PIN/Password 为原文，仅在应用层哈希后交给持久化。
type AdminUserChange struct {
	ProfileChange
	PIN, StorageLabel                 *string
	QuotaSize                         *int64
	SetPIN, SetStorageLabel, SetQuota bool
	Admin, ShouldChangePassword       *bool
}

// UpdateAdminUser 校验 actor 管理权限和 id 自降权/邮箱冲突，应用 change 并返回更新用户。
// ctx 控制查询，配额变更在原 SQL 更新中同步统计，不把未提供的 nullable 字段清空。
func (s *Identity) UpdateAdminUser(ctx context.Context, actor domain.Actor, id string, change AdminUserChange) (domain.User, error) {
	if e := s.Authorize(actor, "adminUser.update", true); e != nil {
		return domain.User{}, e
	}
	user, e := s.store.UserByID(ctx, id)
	if e != nil {
		return user, userError(e)
	}
	if change.Admin != nil && *change.Admin != actor.User.IsAdmin && actor.User.ID == id {
		return user, fault(domain.Invalid, "Admin status can only be changed by another admin")
	}
	if change.Email != nil {
		other, e := s.store.UserByEmail(ctx, *change.Email)
		if e == nil && other.ID != id {
			return user, fault(domain.Invalid, "Email is not available")
		}
		if e != nil && !errors.Is(e, ports.ErrNotFound) {
			return user, e
		}
	}
	if change.StorageLabel != nil && *change.StorageLabel != "" {
		other, e := s.store.UserByStorageLabel(ctx, *change.StorageLabel)
		if e == nil && other.ID != id {
			return user, fault(domain.Invalid, "Storage label already in use by another account")
		}
		if e != nil && !errors.Is(e, ports.ErrNotFound) {
			return user, e
		}
	}
	patch := domain.UserPatch{Name: change.Name, Email: change.Email, Admin: change.Admin, ShouldChangePassword: change.ShouldChangePassword, AvatarColor: change.AvatarColor, SetAvatarColor: change.SetAvatarColor, SetPIN: change.SetPIN, PIN: change.PIN, SetStorageLabel: change.SetStorageLabel, StorageLabel: change.StorageLabel, SetQuota: change.SetQuota, QuotaSize: change.QuotaSize}
	if change.SetQuota && change.QuotaSize != nil {
		if *change.QuotaSize < 0 || *change.QuotaSize > 9007199254740991 {
			return user, fault(domain.Invalid, "Validation failed")
		}
		patch.SyncQuotaUsage = *change.QuotaSize > 0 && (user.QuotaSize == nil || *user.QuotaSize != *change.QuotaSize)
	}
	if change.Password != nil && *change.Password != "" {
		hash, e := bcrypt.GenerateFromPassword(passwordBytes(*change.Password), 10)
		if e != nil {
			return user, e
		}
		text := string(hash)
		patch.Password = &text
	}
	if change.PIN != nil {
		hash, e := bcrypt.GenerateFromPassword(passwordBytes(*change.PIN), 10)
		if e != nil {
			return user, e
		}
		text := string(hash)
		patch.PIN = &text
	}
	return s.store.UpdateUser(ctx, id, patch)
}

// HasAdmin 在 ctx 控制下读取初始化状态，用于公开首次注册入口，不暴露持久化接口。
func (s *Identity) HasAdmin(ctx context.Context) (bool, error) { return s.store.HasAdmin(ctx) }

// Users 验证 actor 的管理读取权限后列出有效账号，ctx 控制查询，返回独立用户列表。
func (s *Identity) Users(ctx context.Context, actor domain.Actor) ([]domain.User, error) {
	if err := s.Authorize(actor, "adminUser.read", true); err != nil {
		return nil, err
	}
	return s.store.ListUsers(ctx)
}

// User 验证 actor 的管理读取权限后查询 id，ctx 控制查询，不存在返回存储无行错误。
func (s *Identity) User(ctx context.Context, actor domain.Actor, id string) (domain.User, error) {
	if err := s.Authorize(actor, "adminUser.read", true); err != nil {
		return domain.User{}, err
	}
	return s.store.UserIncludingDeleted(ctx, id)
}

// CreateUser 验证 actor 的管理创建权限后保存 input，ctx 控制全部数据库等待。
func (s *Identity) CreateUser(ctx context.Context, actor domain.Actor, input Registration) (domain.User, error) {
	if err := s.Authorize(actor, "adminUser.create", true); err != nil {
		return domain.User{}, err
	}
	return s.register(ctx, input, false)
}

// UpdateProfile 为 actor 自己应用 patch，ctx 控制持久化，返回更新用户，不能操作其他账号。
func (s *Identity) UpdateProfile(ctx context.Context, actor domain.Actor, change ProfileChange) (domain.User, error) {
	if err := s.Authorize(actor, "user.update", false); err != nil {
		return domain.User{}, err
	}
	if change.Email != nil {
		existing, err := s.store.UserByEmail(ctx, *change.Email)
		if err == nil && existing.ID != actor.User.ID {
			return domain.User{}, fault(domain.Invalid, "Email is not available")
		}
		if err != nil && !errors.Is(err, ports.ErrNotFound) {
			return domain.User{}, err
		}
	}
	patch := domain.UserPatch{Name: change.Name, Email: change.Email, AvatarColor: change.AvatarColor, SetAvatarColor: change.SetAvatarColor}
	if change.Password != nil && *change.Password != "" {
		hash, err := bcrypt.GenerateFromPassword(passwordBytes(*change.Password), 10)
		if err != nil {
			return domain.User{}, err
		}
		text := string(hash)
		no := false
		patch.Password = &text
		patch.ShouldChangePassword = &no
	}
	// 上游忽略未知键及空密码后，空UPDATE由Kysely拒绝并进入原路由500封套；不能把它变成一次成功写入。
	if patch.Name == nil && patch.Email == nil && patch.Password == nil && !patch.SetAvatarColor {
		return domain.User{}, errors.New("empty user profile update")
	}
	return s.store.UpdateUser(ctx, actor.User.ID, patch)
}

// Keys 验证 actor 的密钥读取权限后返回本账号元数据，ctx 控制查询，不返回凭据。
func (s *Identity) Keys(ctx context.Context, actor domain.Actor) ([]domain.APIKey, error) {
	if err := s.Authorize(actor, "apiKey.read", false); err != nil {
		return nil, err
	}
	return s.store.APIKeys(ctx, actor.User.ID)
}

// Key 在 actor 的账号范围内查询 id，ctx 控制查询，跨账号与不存在都返回相同无行错误。
func (s *Identity) Key(ctx context.Context, actor domain.Actor, id string) (domain.APIKey, error) {
	if err := s.Authorize(actor, "apiKey.read", false); err != nil {
		return domain.APIKey{}, err
	}
	return s.store.APIKey(ctx, actor.User.ID, id)
}

// UpdateKey 为 actor 的 id 应用 patch，ctx 控制持久化；有效输入先查所有权，再检查授予上限。
func (s *Identity) UpdateKey(ctx context.Context, actor domain.Actor, id string, patch domain.APIKeyPatch) (domain.APIKey, error) {
	if err := s.Authorize(actor, "apiKey.update", false); err != nil {
		return domain.APIKey{}, err
	}
	if patch.Permissions != nil {
		if len(patch.Permissions) == 0 || !validPermissions(patch.Permissions) {
			return domain.APIKey{}, fault(domain.Invalid, "Validation failed")
		}
	}
	// 原服务不以权限授予错误代替“不属于本人/不存在”；查询限定actor账号，不透露其他所有者。
	if _, err := s.store.APIKey(ctx, actor.User.ID, id); err != nil {
		return domain.APIKey{}, err
	}
	if patch.Name == nil && patch.Permissions == nil && patch.Hash == nil {
		return domain.APIKey{}, errors.New("empty API key update")
	}
	if patch.Permissions != nil {
		if actor.Key != nil {
			for _, p := range patch.Permissions {
				if !granted(actor.Key.Permissions, p) {
					return domain.APIKey{}, fault(domain.Invalid, "Cannot grant permissions you do not have")
				}
			}
		}
	}
	return s.store.UpdateAPIKey(ctx, actor.User.ID, id, patch)
}

// DeleteKey 只删除 actor 的 id；ctx 控制查询，返回是否实际删除，不越过账号范围。
func (s *Identity) DeleteKey(ctx context.Context, actor domain.Actor, id string) (bool, error) {
	if err := s.Authorize(actor, "apiKey.delete", false); err != nil {
		return false, err
	}
	return s.store.DeleteAPIKey(ctx, actor.User.ID, id)
}

// validPermissions 检查 permissions 中每个值都存在于 owning source 的权限定义，不接受任意字符串。
func validPermissions(permissions []string) bool {
	for _, permission := range permissions {
		found := false
		for _, known := range domain.Permissions {
			if permission == known {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
