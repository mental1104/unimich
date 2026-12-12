package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

type PipelineCandidate = sqlcgen.PipelineBackfillRow

// BackfillPage 在发现锁内投递一页。游标仅用于提速，重启后依据持久任务状态重新检查。
// 不预写 queued，避免 Redis 写入失败时留下并不存在的任务。
func BackfillPage(ctx context.Context, pool *pgxpool.Pool, stage, after string, send func([]PipelineCandidate) error) (string, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return after, err
	}
	defer tx.Rollback(context.Background())
	q := sqlcgen.New(tx)
	ok, err := q.LockPipelineBackfill(ctx)
	if err != nil || !ok {
		return after, err
	}
	from := after
	if from == "" {
		from = "00000000-0000-0000-0000-000000000000"
	}
	end, err := q.PipelinePageEnd(ctx, from)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return after, err
	}
	through := end
	if through == "" {
		through = "ffffffff-ffff-ffff-ffff-ffffffffffff"
	}
	rows, err := q.PipelineBackfill(ctx, sqlcgen.PipelineBackfillParams{Stage: stage, AfterID: from, ThroughID: through})
	if err != nil {
		return after, err
	}
	if len(rows) > 0 {
		if err = send(rows); err != nil {
			return after, err
		}
		if len(rows) == 64 {
			end = rows[len(rows)-1].ID
		}
	}
	return end, nil
}
