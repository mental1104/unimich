package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.WorkerUserDeletionStore = (*IdentityStore)(nil)

// WorkerDeletingUser 在 ctx 下读取 id 的删除快照；缺失返回 nil,nil，非有限日期不能通过常规保护窗口。
func (s *IdentityStore) WorkerDeletingUser(ctx context.Context, id string) (*ports.WorkerDeletingUser, error) {
	r, err := s.queries.WorkerDeletingUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	user := &ports.WorkerDeletingUser{ID: r.ID, StorageLabel: r.StorageLabel}
	if r.DeletedText != "" {
		var timestamp pgtype.Timestamptz
		if err := timestamp.Scan(r.DeletedText); err != nil {
			return nil, err
		}
		if timestamp.Valid && timestamp.InfinityModifier == pgtype.Finite {
			user.DeletedAt = &timestamp.Time
		}
	}
	return user, nil
}

// DeleteWorkerUserAlbums 仅硬删除 id 拥有的相册；各表级联仍由原 schema 决定，错误不回滚先前文件删除。
func (s *IdentityStore) DeleteWorkerUserAlbums(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerUserAlbums(ctx, id))
}

// DeleteWorkerUser 在 ctx 下独立硬删除 id，零行沿用原成功行为，不添加 ORM 钩子或补偿。
func (s *IdentityStore) DeleteWorkerUser(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerUser(ctx, id))
}
