package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// SetUserProfileImage 在 ctx 下按 id 更新真实 path/changedAt；不解析客户端路径，不执行文件删除。
func (s *IdentityStore) SetUserProfileImage(ctx context.Context, id, path string, changedAt time.Time) (domain.User, error) {
	row, e := s.queries.SetUserProfileImage(ctx, sqlcgen.SetUserProfileImageParams{ID: id, Path: path, ChangedAt: changedAt})
	return userModel(row), databaseError(e)
}
