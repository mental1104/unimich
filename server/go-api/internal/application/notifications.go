package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Notifications 实现用户通知读改删和管理员创建；不把管理员视为其他通知的 owner。
type Notifications struct{ store ports.NotificationStore }

// NewNotifications 绑定 store；原邮件、事件通知和周期清理由原 worker 保留。
func NewNotifications(store ports.NotificationStore) *Notifications {
	return &Notifications{store: store}
}

// require 检查 actor 对 ids 的 permission，任何混合批次失败都发生在写入前。
func (s *Notifications) require(ctx context.Context, actor domain.Actor, ids []string, permission string) error {
	owned, e := s.store.OwnedNotificationIDs(ctx, actor.User.ID, ids)
	if e != nil {
		return e
	}
	found := stringSet(owned)
	for _, id := range ids {
		if actor.SharedLink != nil || !found[id] {
			return fault(domain.Invalid, "Not found or no "+permission+" access")
		}
	}
	return nil
}

// List 在 ctx 下返回 actor/query 对应列表，不让未提供 unread 默认变为仅未读。
func (s *Notifications) List(ctx context.Context, actor domain.Actor, query domain.NotificationQuery) ([]domain.Notification, error) {
	return s.store.Notifications(ctx, actor.User.ID, query)
}

// Get 在 ctx 下验证 actor 对 id 可读后执行原异常 get 条件；无结果返回原 400。
func (s *Notifications) Get(ctx context.Context, actor domain.Actor, id string) (domain.Notification, error) {
	if e := s.require(ctx, actor, []string{id}, "notification.read"); e != nil {
		return domain.Notification{}, e
	}
	value, e := s.store.Notification(ctx, id)
	if errors.Is(e, ports.ErrNotFound) {
		e = fault(domain.Invalid, "Notification not found")
	}
	return value, e
}

// Create 在 ctx 下保存已由路由验证管理员权限的 actor/input；不额外发送原服务没有的实时通知。
func (s *Notifications) Create(ctx context.Context, actor domain.Actor, input domain.NotificationCreate) (domain.Notification, error) {
	value, e := s.store.CreateNotification(ctx, input)
	if e != nil {
		return value, fault(domain.Internal, "Failed to create notification")
	}
	return value, nil
}

// Update 在 ctx 下检查 actor 对 id 的权限，再应用 patch；已删除记录仍按原更新失败。
func (s *Notifications) Update(ctx context.Context, actor domain.Actor, id string, patch domain.NotificationPatch) (domain.Notification, error) {
	if e := s.require(ctx, actor, []string{id}, "notification.update"); e != nil {
		return domain.Notification{}, e
	}
	value, e := s.store.UpdateNotification(ctx, id, patch)
	if e != nil {
		return value, fault(domain.Internal, "Failed to update notification")
	}
	return value, nil
}

// UpdateAll 在 ctx 下先检查 actor 的全部 ids，再写 patch，重复 ID 不增加权限。
func (s *Notifications) UpdateAll(ctx context.Context, actor domain.Actor, ids []string, patch domain.NotificationPatch) error {
	if e := s.require(ctx, actor, ids, "notification.update"); e != nil {
		return e
	}
	if e := s.store.UpdateNotifications(ctx, ids, patch); e != nil {
		return fault(domain.Internal, "Failed to update notifications")
	}
	return nil
}

// Delete 在 ctx 下检查 actor 的全部 ids 后软删除，原片与其他用户通知不受影响。
func (s *Notifications) Delete(ctx context.Context, actor domain.Actor, ids []string) error {
	if e := s.require(ctx, actor, ids, "notification.delete"); e != nil {
		return e
	}
	return s.store.DeleteNotifications(ctx, ids)
}
