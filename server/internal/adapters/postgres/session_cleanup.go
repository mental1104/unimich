package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

var _ ports.SessionCleanupStore = (*IdentityStore)(nil)

// CleanupExpiredSessions 在 ctx 下执行单条原子删除，参数均为包含边界；取消交由 pgx 中断。
// 只返回直接删除行数，保留数据库错误；不自己关闭连接或启动数据库迁移。
func (s *IdentityStore) CleanupExpiredSessions(ctx context.Context, cutoff, now time.Time) (int64, error) {
	return s.queries.CleanupExpiredWorkerSessions(ctx, sqlcgen.CleanupExpiredWorkerSessionsParams{InactiveBefore: cutoff, ExpiredBefore: now})
}
