package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// WorkerJobAdmins 是 worker JobError 的完整管理员读取边界，不替换 API 的 EXISTS 检查。
type WorkerJobAdmins struct{ queries *sqlcgen.Queries }

// NewWorkerJobAdmins 借用角色 pool；构造不查询数据库或缓存管理员，避免账号变化后使用过期结果。
func NewWorkerJobAdmins(pool *pgxpool.Pool) *WorkerJobAdmins {
	return &WorkerJobAdmins{sqlcgen.New(pool)}
}

// HasAdmin 在 ctx 下执行原全字段/metadata 关联查询后判断首个管理员；任何 SQL/解码错误原样失败。
func (s *WorkerJobAdmins) HasAdmin(ctx context.Context) (bool, error) {
	rows, err := s.queries.WorkerJobAdmins(ctx)
	return len(rows) > 0, workerStoreFailure(err)
}
