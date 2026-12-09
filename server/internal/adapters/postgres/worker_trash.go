package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"iter"
)

var _ ports.WorkerTrashStore = (*IdentityStore)(nil)

// WorkerTrashAssets 用 pgx rows 流保留原单条 SELECT 快照；sqlc :many 会收集整份结果，故此处不调用收集型方法。
// selection 决定固定静态 SQL，ctx 控制查询/迭代；yield 返回 false 时立即关闭 rows，避免入队失败泄漏连接。
func (s *IdentityStore) WorkerTrashAssets(ctx context.Context, selection ports.WorkerTrashSelection) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		query := ""
		args := []any{}
		switch selection.Mode {
		case ports.WorkerTrashExpired:
			query = `SELECT id FROM public.asset WHERE "deletedAt" <= $1`
			args = append(args, selection.Cutoff)
		case ports.WorkerTrashDeleted:
			query = `SELECT id FROM public.asset WHERE status = 'deleted'`
		default:
			yield("", errors.New("unsupported worker trash selection"))
			return
		}
		rows, err := s.pool.Query(ctx, query, args...)
		if err != nil {
			yield("", workerStoreFailure(err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				yield("", workerStoreFailure(err))
				return
			}
			if !yield(id, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield("", workerStoreFailure(err))
		}
	}
}
