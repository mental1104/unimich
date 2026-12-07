package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// NotificationStore 操作原通知记录；所有 ctx 取消向数据库传播，不发送邮件或执行清理任务。
type NotificationStore interface {
	// OwnedNotificationIDs 查询 userID 拥有的 ids，软删除记录仍参与授权。
	OwnedNotificationIDs(ctx context.Context, userID string, ids []string) ([]string, error)
	// Notifications 查询 userID/query 的未删除通知，按创建时间倒序。
	Notifications(ctx context.Context, userID string, query domain.NotificationQuery) ([]domain.Notification, error)
	// Notification 读取 id，严格保留原仅软删除记录可被 get 查到的条件。
	Notification(ctx context.Context, id string) (domain.Notification, error)
	// CreateNotification 保存 input，目标用户不存在时保留原数据库 FK 错误。
	CreateNotification(ctx context.Context, input domain.NotificationCreate) (domain.Notification, error)
	// UpdateNotification 为未软删除 id 写 patch 并返回真实记录。
	UpdateNotification(ctx context.Context, id string, patch domain.NotificationPatch) (domain.Notification, error)
	// UpdateNotifications 对 ids 写 patch，包含软删除记录。
	UpdateNotifications(ctx context.Context, ids []string, patch domain.NotificationPatch) error
	// DeleteNotifications 将 ids 标记软删除，重复删除刷新时间。
	DeleteNotifications(ctx context.Context, ids []string) error
}
