package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerNotificationStore 借用原共享 pool 与既有本地通知写入器，不拥有连接生命周期。
type WorkerNotificationStore struct {
	*IdentityStore
	notification *MediaStore
}

// NewWorkerNotificationStore 以 pool 组装原通知 SQL，不读取用户或创建记录。
func NewWorkerNotificationStore(pool *pgxpool.Pool) *WorkerNotificationStore {
	return &WorkerNotificationStore{NewIdentityStore(pool), NewWorkerMediaStore(pool, config.IphoneBackup{})}
}

// WorkerNotificationUser 在 ctx 下读取未删除 id；缺失返回 nil，其他 SQL/JSON 错误传播。
func (s *WorkerNotificationStore) WorkerNotificationUser(ctx context.Context, id string) (*ports.WorkerNotificationUser, error) {
	raw, err := s.queries.WorkerNotificationUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var value ports.WorkerNotificationUser
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

// WorkerNotificationAlbum 在 ctx 下读取未删除 id 的通知投影；缺失不创建任何通知。
func (s *WorkerNotificationStore) WorkerNotificationAlbum(ctx context.Context, id string) (*ports.WorkerNotificationAlbum, error) {
	raw, err := s.queries.WorkerNotificationAlbum(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	var value ports.WorkerNotificationAlbum
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

// WorkerNotificationThumbnailPaths 在 ctx 下读取 id 全部原缩略图路径，空列表保留为空集合。
func (s *WorkerNotificationStore) WorkerNotificationThumbnailPaths(ctx context.Context, id string) ([]string, error) {
	return s.queries.WorkerNotificationThumbnailPaths(ctx, id)
}

// WorkerCreateNotification 在 ctx 下复用原 notification 插入及公开字段映射，失败不伪造事件。
func (s *WorkerNotificationStore) WorkerCreateNotification(ctx context.Context, input domain.NotificationCreate) (domain.Notification, error) {
	return s.notification.CreateNotification(ctx, input)
}
