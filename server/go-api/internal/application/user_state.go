package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"golang.org/x/crypto/bcrypt"
	"time"
)

// metadataValue 在 metadata 中解析 key 的业务 JSON 到 dst，缺失返回 false，不把 JSON 当内部通用模型。
func metadataValue(metadata []domain.Metadata, key string, dst any) (bool, error) {
	for _, m := range metadata {
		if m.Key == key {
			return true, json.Unmarshal(m.Value, dst)
		}
	}
	return false, nil
}

// userError 将用户作用域的无行错误转换为既有业务错误，其余底层错误保留为内部错误。
func userError(err error) error {
	if errors.Is(err, ports.ErrNotFound) {
		return fault(domain.Invalid, "User not found")
	}
	return err
}

// Preferences 获取 actor 的 userID 偏好；admin 为真时要求管理权限，否则只允许本人，ctx 控制查询。
func (s *Identity) Preferences(ctx context.Context, actor domain.Actor, userID string, admin bool) (domain.Preferences, error) {
	permission := "userPreference.read"
	if admin {
		permission = "adminUser.read"
	}
	if e := s.Authorize(actor, permission, admin); e != nil {
		return domain.Preferences{}, e
	}
	if !admin && userID != actor.User.ID {
		return domain.Preferences{}, fault(domain.Forbidden, "Forbidden")
	}
	if _, e := s.store.UserIncludingDeleted(ctx, userID); e != nil {
		return domain.Preferences{}, userError(e)
	}
	metadata, e := s.store.UserMetadata(ctx, userID)
	if e != nil {
		return domain.Preferences{}, e
	}
	result := domain.DefaultPreferences()
	_, e = metadataValue(metadata, "preferences", &result)
	return result, e
}

// UpdatePreferences 验证 actor 的修改权限，将 patch 合并到 userID 的实际偏好后持久化；ctx 控制全部等待。
func (s *Identity) UpdatePreferences(ctx context.Context, actor domain.Actor, userID string, admin bool, patch domain.PreferencesPatch) (domain.Preferences, error) {
	permission := "userPreference.update"
	if admin {
		permission = "adminUser.update"
	}
	if e := s.Authorize(actor, permission, admin); e != nil {
		return domain.Preferences{}, e
	}
	if !admin && userID != actor.User.ID {
		return domain.Preferences{}, fault(domain.Forbidden, "Forbidden")
	}
	if _, e := s.store.UserByID(ctx, userID); e != nil {
		return domain.Preferences{}, userError(e)
	}
	metadata, e := s.store.UserMetadata(ctx, userID)
	if e != nil {
		return domain.Preferences{}, e
	}
	result := domain.DefaultPreferences()
	if _, e = metadataValue(metadata, "preferences", &result); e != nil {
		return result, e
	}
	data, e := json.Marshal(patch)
	if e != nil {
		return result, e
	}
	if e = json.Unmarshal(data, &result); e != nil {
		return result, e
	}
	if result.Memories.Duration < 1 || result.People.MinimumFaces < 1 || result.Download.ArchiveSize < 1 || result.Download.ArchiveSize > 9007199254740991 || result.Memories.Duration > 9007199254740991 || result.People.MinimumFaces > 9007199254740991 {
		return result, fault(domain.Invalid, "Validation failed")
	}
	if result.Albums.DefaultAssetOrder != "asc" && result.Albums.DefaultAssetOrder != "desc" {
		return result, fault(domain.Invalid, "Validation failed")
	}
	if result.People.UpdateStrategy != "self" && result.People.UpdateStrategy != "everyone" {
		return result, fault(domain.Invalid, "Validation failed")
	}
	value, e := preferencesDifference(result)
	if e != nil {
		return result, e
	}
	e = s.store.PutMetadata(ctx, userID, "preferences", value)
	return result, e
}

// preferencesDifference 仅序列化 value 中偏离当前默认值且非空的叶子，保持原服务升级默认值可继续生效。
// JSON map 只用于持久化编码边界，不替代类型明确的 Preferences 业务模型。
func preferencesDifference(value domain.Preferences) (json.RawMessage, error) {
	updated, e := json.Marshal(value)
	if e != nil {
		return nil, e
	}
	defaults, e := json.Marshal(domain.DefaultPreferences())
	if e != nil {
		return nil, e
	}
	var current, base map[string]map[string]json.RawMessage
	if e = json.Unmarshal(updated, &current); e != nil {
		return nil, e
	}
	if e = json.Unmarshal(defaults, &base); e != nil {
		return nil, e
	}
	difference := make(map[string]map[string]json.RawMessage)
	for group, fields := range base {
		for field, defaultValue := range fields {
			newValue := current[group][field]
			if len(newValue) == 0 || bytes.Equal(newValue, defaultValue) || bytes.Equal(newValue, []byte("null")) || bytes.Equal(newValue, []byte(`""`)) {
				continue
			}
			if difference[group] == nil {
				difference[group] = make(map[string]json.RawMessage)
			}
			difference[group][field] = newValue
		}
	}
	return json.Marshal(difference)
}

// Onboarding 读取 actor 本人的引导状态，ctx 控制查询；缺失 metadata 按原协议返回 false。
func (s *Identity) Onboarding(ctx context.Context, actor domain.Actor) (bool, error) {
	if e := s.Authorize(actor, "userOnboarding.read", false); e != nil {
		return false, e
	}
	metadata, e := s.store.UserMetadata(ctx, actor.User.ID)
	if e != nil {
		return false, e
	}
	var value struct {
		Onboarded bool `json:"isOnboarded"`
	}
	_, e = metadataValue(metadata, "onboarding", &value)
	return value.Onboarded, e
}

// SetOnboarding 为 actor 保存明确的 value；nil 表示删除 metadata，ctx 控制持久化。
func (s *Identity) SetOnboarding(ctx context.Context, actor domain.Actor, value *bool) error {
	permission := "userOnboarding.update"
	if value == nil {
		permission = "userOnboarding.delete"
	}
	if e := s.Authorize(actor, permission, false); e != nil {
		return e
	}
	if value == nil {
		return s.store.DeleteMetadata(ctx, actor.User.ID, "onboarding")
	}
	data, e := json.Marshal(struct {
		Onboarded bool `json:"isOnboarded"`
	}{*value})
	if e != nil {
		return e
	}
	return s.store.PutMetadata(ctx, actor.User.ID, "onboarding", data)
}

// Sessions 读取 actor 的 userID 会话，admin 为真要求管理会话权限，否则只能读取本人；ctx 控制查询。
func (s *Identity) Sessions(ctx context.Context, actor domain.Actor, userID string, admin bool) ([]domain.Session, error) {
	permission := "session.read"
	if admin {
		permission = "adminSession.read"
	}
	if e := s.Authorize(actor, permission, admin); e != nil {
		return nil, e
	}
	if !admin && userID != actor.User.ID {
		return nil, fault(domain.Forbidden, "Forbidden")
	}
	return s.store.Sessions(ctx, userID)
}

// CreateSession 为 actor 创建具有 seconds 有效期的子会话；nil 表示无固定到期，设备字符串为客户端描述。
// ctx 控制数据库等待；返回会话与一次性原始 token，不允许 API Key 身份派生会话。
func (s *Identity) CreateSession(ctx context.Context, actor domain.Actor, seconds *int64, deviceOS, deviceType string) (domain.Session, string, error) {
	if e := s.Authorize(actor, "session.create", false); e != nil {
		return domain.Session{}, "", e
	}
	if actor.Session == nil {
		return domain.Session{}, "", fault(domain.Invalid, "This endpoint can only be used with a session token")
	}
	var until *time.Time
	if seconds != nil {
		if *seconds < 1 || *seconds > 9223372036 {
			return domain.Session{}, "", fault(domain.Invalid, "Validation failed")
		}
		t := time.Now().Add(time.Duration(*seconds) * time.Second)
		until = &t
	}
	token, hash, e := secret()
	if e != nil {
		return domain.Session{}, "", e
	}
	session, e := s.store.ChildSession(ctx, domain.SessionCreate{UserID: actor.User.ID, ParentID: actor.Session.ID, Hash: hash, ExpiresAt: until, DeviceOS: deviceOS, DeviceType: deviceType})
	return session, token, e
}

// UpdateSession 设置 actor 拥有的 id 的 pending 标志，nil 表示没有合法更新字段，ctx 控制查询。
func (s *Identity) UpdateSession(ctx context.Context, actor domain.Actor, id string, pending *bool) (domain.Session, error) {
	if e := s.Authorize(actor, "session.update", false); e != nil {
		return domain.Session{}, e
	}
	if _, e := s.store.OwnedSession(ctx, actor.User.ID, id); e != nil {
		if errors.Is(e, ports.ErrNotFound) {
			return domain.Session{}, fault(domain.Invalid, "Not found or no session.update access")
		}
		return domain.Session{}, e
	}
	if pending == nil {
		return domain.Session{}, fault(domain.Invalid, "No fields to update")
	}
	return s.store.ResetSessionSync(ctx, actor.User.ID, id, *pending)
}

// DeleteSessions 撤销 actor 的指定 id；id 为空时撤销除当前登录之外的全部会话，ctx 控制持久化。
func (s *Identity) DeleteSessions(ctx context.Context, actor domain.Actor, id string) error {
	if e := s.Authorize(actor, "session.delete", false); e != nil {
		return e
	}
	if id == "" {
		current := "00000000-0000-0000-0000-000000000000"
		if actor.Session != nil {
			current = actor.Session.ID
		}
		return s.store.InvalidateOtherSessions(ctx, actor.User.ID, current)
	}
	deleted, e := s.store.DeleteOwnedSession(ctx, actor.User.ID, id)
	if e != nil {
		return e
	}
	if !deleted {
		return fault(domain.Invalid, "Not found or no authDevice.delete access")
	}
	return nil
}

// validatePIN 核对 user 已有 PIN，password 优先于 pinCode；两者均为空时返回缺少凭据错误。
func validatePIN(user domain.User, password, pinCode *string) error {
	if user.PIN == nil {
		return fault(domain.Invalid, "User does not have a PIN code")
	}
	if password != nil && *password != "" {
		if user.Password == nil || bcrypt.CompareHashAndPassword([]byte(*user.Password), passwordBytes(*password)) != nil {
			return fault(domain.Invalid, "Wrong password")
		}
		return nil
	}
	if pinCode != nil && *pinCode != "" {
		if bcrypt.CompareHashAndPassword([]byte(*user.PIN), passwordBytes(*pinCode)) != nil {
			return fault(domain.Invalid, "Wrong PIN code")
		}
		return nil
	}
	return fault(domain.Invalid, "Either password or pinCode is required")
}

// PIN 设置、修改或重置 actor 的 PIN；action 为 create/update/delete，challenge 只在验证时使用。
// next 为新六位数字，password/pinCode 是旧凭据；ctx 控制写入，重置时原子锁定全部会话。
func (s *Identity) PIN(ctx context.Context, actor domain.Actor, action string, password, pinCode *string, next string) error {
	permission := "pinCode." + action
	if e := s.Authorize(actor, permission, false); e != nil {
		return e
	}
	if action == "create" {
		if actor.User.PIN != nil {
			return fault(domain.Invalid, "User already has a PIN code")
		}
	} else {
		if e := validatePIN(actor.User, password, pinCode); e != nil {
			return e
		}
	}
	if action == "delete" {
		return s.store.UserPIN(ctx, actor.User.ID, nil, true)
	}
	hash, e := bcrypt.GenerateFromPassword(passwordBytes(next), 10)
	if e != nil {
		return e
	}
	text := string(hash)
	return s.store.UserPIN(ctx, actor.User.ID, &text, false)
}

// LockSession 设置 actor 拥有的 id 为锁定状态，id 为空表示当前会话；ctx 控制查询。
func (s *Identity) LockSession(ctx context.Context, actor domain.Actor, id string) error {
	if id == "" {
		if e := s.Authorize(actor, "all", false); e != nil {
			return e
		}
		if actor.Session == nil {
			return fault(domain.Invalid, "This endpoint can only be used with a session token")
		}
		id = actor.Session.ID
	} else if e := s.Authorize(actor, "session.lock", false); e != nil {
		return e
	}
	changed, e := s.store.SessionPINExpiry(ctx, actor.User.ID, id, nil)
	if e != nil {
		return e
	}
	if !changed {
		return fault(domain.Invalid, "Not found or no session.lock access")
	}
	return nil
}

// UnlockSession 核对 actor 当前 PIN 并解锁十五分钟，pinCode 为旧 PIN，ctx 控制持久化。
func (s *Identity) UnlockSession(ctx context.Context, actor domain.Actor, pinCode *string) error {
	if e := s.Authorize(actor, "all", false); e != nil {
		return e
	}
	if actor.Session == nil {
		return fault(domain.Invalid, "This endpoint can only be used with a session token")
	}
	if e := validatePIN(actor.User, nil, pinCode); e != nil {
		return e
	}
	until := time.Now().Add(15 * time.Minute)
	_, e := s.store.SessionPINExpiry(ctx, actor.User.ID, actor.Session.ID, &until)
	return e
}

// Calendar 读取 actor 的 userID 资源并填充连续 UTC 日期；admin 限定管理入口，ctx 控制数据库查询。
func (s *Identity) Calendar(ctx context.Context, actor domain.Actor, userID string, admin bool, from, to time.Time, taken bool) (domain.CalendarSeries, error) {
	permission := "user.read"
	if admin {
		permission = "adminUser.read"
	}
	if e := s.Authorize(actor, permission, admin); e != nil {
		return domain.CalendarSeries{}, e
	}
	if !admin && userID != actor.User.ID {
		return domain.CalendarSeries{}, fault(domain.Forbidden, "Forbidden")
	}
	if _, e := s.store.UserByID(ctx, userID); e != nil {
		return domain.CalendarSeries{}, userError(e)
	}
	if from.After(to) {
		return domain.CalendarSeries{}, fault(domain.Invalid, "Validation failed")
	}
	counts, e := s.store.CalendarCounts(ctx, userID, domain.CalendarQuery{From: from, Until: to.AddDate(0, 0, 1), Taken: taken})
	if e != nil {
		return domain.CalendarSeries{}, e
	}
	byDate := make(map[string]int64, len(counts))
	for _, item := range counts {
		byDate[item.Date.UTC().Format("2006-01-02")] = item.Count
	}
	result := domain.CalendarSeries{From: from.Format("2006-01-02"), To: to.Format("2006-01-02"), Series: []domain.CalendarDay{}}
	for date := from; !date.After(to); date = date.AddDate(0, 0, 1) {
		key := date.Format("2006-01-02")
		count := byDate[key]
		result.Series = append(result.Series, domain.CalendarDay{Date: key, Count: count})
		result.Total += count
	}
	return result, nil
}

// UserStatistics 在 ctx 控制下查询 userID 的真实资产统计，actor 必须具备管理读取权限。
func (s *Identity) UserStatistics(ctx context.Context, actor domain.Actor, userID string, query domain.AssetStatisticsQuery) (domain.AssetStatistics, error) {
	if e := s.Authorize(actor, "adminUser.read", true); e != nil {
		return domain.AssetStatistics{}, e
	}
	return s.store.UserStatistics(ctx, userID, query)
}

// TrashUser 标记 id 用户与其相册软删除；force 为真再投递原 worker 删除任务，ctx 控制所有等待。
// 返回删除状态快照，不把任务受理当作数据库和文件已经清理。
func (s *Identity) TrashUser(ctx context.Context, actor domain.Actor, id string, force bool) (domain.User, error) {
	if e := s.Authorize(actor, "adminUser.delete", true); e != nil {
		return domain.User{}, e
	}
	if actor.User.ID == id {
		return domain.User{}, fault(domain.Forbidden, "Cannot delete your own account")
	}
	user, e := s.store.TrashUser(ctx, id, force)
	if e != nil {
		return user, userError(e)
	}
	if force {
		if _, e = s.jobs.DeleteUser(ctx, id, true); e != nil {
			return user, e
		}
	}
	return user, nil
}

// RestoreUser 恢复 id 用户与其相册，ctx 控制事务，actor 必须具备管理删除权限。
func (s *Identity) RestoreUser(ctx context.Context, actor domain.Actor, id string) (domain.User, error) {
	if e := s.Authorize(actor, "adminUser.delete", true); e != nil {
		return domain.User{}, e
	}
	user, e := s.store.RestoreUser(ctx, id)
	return user, userError(e)
}
