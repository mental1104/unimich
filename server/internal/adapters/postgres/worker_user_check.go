package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

var _ ports.WorkerUserDeleteSelection = (*IdentityStore)(nil)

// WorkerUsersBefore 在 ctx 下读取严格早于 cutoff 的所有用户 ID；保留原查询的无排序/无状态过滤。
// 不执行软删/硬删或迁移，查询失败映射为原 PostgreSQL 错误文本。
func (s *IdentityStore) WorkerUsersBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	ids, err := s.queries.WorkerUsersBefore(ctx, cutoff)
	return ids, workerStoreFailure(err)
}
