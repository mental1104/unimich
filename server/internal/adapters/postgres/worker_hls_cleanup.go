package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// WorkerHLSStore 是单个 worker 角色的 HLS 清理适配器；localGate 对应原 AsyncLock，避免本地等待者占满 SQL 池。
// pool 由装配层拥有，锁连接与业务查询分离，连接池至少需要两个连接；不执行生产迁移。
type WorkerHLSStore struct {
	pool      *pgxpool.Pool
	queries   *sqlcgen.Queries
	localGate chan struct{}
}

// NewWorkerHLSStore 借用 pool，返回角色内共用的清理实例；构造不连接数据库，不启动 goroutine。
func NewWorkerHLSStore(pool *pgxpool.Pool) *WorkerHLSStore {
	return &WorkerHLSStore{pool, sqlcgen.New(pool), make(chan struct{}, 1)}
}

// WithWorkerHLSCleanupLock 在 ctx 下串行取得本地门与原 850 PG 会话锁，执行 callback 后独立超时解锁。
// 任意锁查询失败都关闭物理连接，禁止将可能仍持锁的会话归池；解锁错误按原 finally 覆盖 callback 错误。
func (s *WorkerHLSStore) WithWorkerHLSCleanupLock(ctx context.Context, callback func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.localGate <- struct{}{}:
	}
	defer func() { <-s.localGate }()
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	if err := q.LockWorkerHLSCleanup(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Hijack 同步移出连接池后关闭，避免异步 Destroy 暂时仍占用池额度或留下不明锁状态。
		_ = connection.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if releaseErr := q.UnlockWorkerHLSCleanup(cleanup); releaseErr != nil {
			_ = connection.Hijack().Close(cleanup)
			err = workerStoreFailure(releaseErr)
		}
	}()
	return callback()
}

// ExpiredWorkerHLSSessions 返回 now 时已经到期且仍关联资产的全部会话，沿用原无排序的单次查询快照。
func (s *WorkerHLSStore) ExpiredWorkerHLSSessions(ctx context.Context, now time.Time) ([]ports.WorkerExpiredHLSSession, error) {
	rows, err := s.queries.ExpiredWorkerHLSSessions(ctx, now)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	sessions := make([]ports.WorkerExpiredHLSSession, len(rows))
	for i, row := range rows {
		sessions[i] = ports.WorkerExpiredHLSSession{ID: row.ID, OwnerID: row.OwnerId}
	}
	return sessions, nil
}

// DeleteWorkerHLSSession 在 ctx 下按 id 独立提交删除，零行成功；不重新检查 expiresAt，保持原竞态语义。
func (s *WorkerHLSStore) DeleteWorkerHLSSession(ctx context.Context, id string) error {
	return workerStoreFailure(s.queries.DeleteWorkerHLSSession(ctx, id))
}
