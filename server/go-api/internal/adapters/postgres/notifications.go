package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// notificationModel 仅映射 row 的原公开字段，NULL 数据省略，owner/updateId 不进入响应。
func notificationModel(row sqlcgen.Notification) domain.Notification {
	data := row.Data
	if string(data) == "null" {
		data = nil
	}
	return domain.Notification{ID: row.ID, CreatedAt: row.CreatedAt, Level: row.Level, Type: row.Type, Title: row.Title, Description: row.Description, Data: data, ReadAt: row.ReadAt}
}

// OwnedNotificationIDs 在 ctx 下查询 userID 的 ids，空集合不访问数据库。
func (s *MediaStore) OwnedNotificationIDs(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.OwnedNotificationIDs(ctx, sqlcgen.OwnedNotificationIDsParams{UserId: &userID, Column2: ids})
}

// Notifications 在 ctx 下读取 userID/query，返回非 nil 创建时间倒序列表。
func (s *MediaStore) Notifications(ctx context.Context, userID string, query domain.NotificationQuery) ([]domain.Notification, error) {
	rows, e := s.q.SearchNotifications(ctx, sqlcgen.SearchNotificationsParams{UserID: userID, ID: query.ID, Level: query.Level, Kind: query.Type, Unread: query.Unread})
	result := make([]domain.Notification, 0, len(rows))
	for _, row := range rows {
		result = append(result, notificationModel(row))
	}
	return result, e
}

// Notification 在 ctx 下读取 id 的原 get 条件，无行映射为端口缺失。
func (s *MediaStore) Notification(ctx context.Context, id string) (domain.Notification, error) {
	row, e := s.q.GetNotification(ctx, id)
	return notificationModel(row), databaseError(e)
}

// CreateNotification 在 ctx 下保存 input；目标外键失败不改成虚构的成功或用户验证错误。
func (s *MediaStore) CreateNotification(ctx context.Context, input domain.NotificationCreate) (domain.Notification, error) {
	row, e := s.q.InsertNotification(ctx, sqlcgen.InsertNotificationParams{UserId: &input.UserID, Level: input.Level, Type: input.Type, Title: input.Title, Description: input.Description, Data: input.Data})
	return notificationModel(row), e
}

// UpdateNotification 在 ctx 下为 id 应用 patch；缺失字段保留原空更新失败，已删除行无结果仍为内部错误。
func (s *MediaStore) UpdateNotification(ctx context.Context, id string, patch domain.NotificationPatch) (domain.Notification, error) {
	if !patch.SetRead {
		return domain.Notification{}, errors.New("empty notification update")
	}
	row, e := s.q.UpdateNotification(ctx, sqlcgen.UpdateNotificationParams{ID: id, ReadAt: patch.ReadAt})
	return notificationModel(row), e
}

// UpdateNotifications 在 ctx 下给 ids 写 patch，保留原对软删除记录的更新及缺失字段失败。
func (s *MediaStore) UpdateNotifications(ctx context.Context, ids []string, patch domain.NotificationPatch) error {
	if !patch.SetRead {
		return errors.New("empty notification update")
	}
	return s.q.UpdateNotifications(ctx, sqlcgen.UpdateNotificationsParams{Column1: ids, ReadAt: patch.ReadAt})
}

// DeleteNotifications 在 ctx 下将 ids 标记为当前 JS 毫秒时间，不直接物理删除。
func (s *MediaStore) DeleteNotifications(ctx context.Context, ids []string) error {
	now := time.Now().UTC().Truncate(time.Millisecond)
	return s.q.DeleteNotifications(ctx, sqlcgen.DeleteNotificationsParams{Column1: ids, DeletedAt: &now})
}
