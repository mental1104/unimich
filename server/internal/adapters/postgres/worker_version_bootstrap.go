package postgres

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerVersionStore 拥有原 800 长期锁连接及 500 历史门；借用 pool，不执行迁移。
// 至少三个池连接供长期锁、历史锁和查询；叠加外层租约/其他模块锁时须增加连接预算。
type WorkerVersionStore struct {
	pool        *pgxpool.Pool
	queries     *sqlcgen.Queries
	historyGate chan struct{}
	mutex       sync.Mutex
	leader      *pgxpool.Conn
	closed      bool
	closeErr    error
}

var _ ports.WorkerVersionBootstrapStore = (*WorkerVersionStore)(nil)

// NewWorkerVersionStore 借用 pool，返回角色内共享对象；构造不争抢领导权或写入历史。
func NewWorkerVersionStore(pool *pgxpool.Pool) *WorkerVersionStore {
	return &WorkerVersionStore{pool: pool, queries: sqlcgen.New(pool), historyGate: make(chan struct{}, 1)}
}

// TryWorkerVersionLeadership 在 ctx 下尝试原 800 锁；成功保留专属连接直到 Close，失败正常归池。
// 锁查询报错时同步移出池并关闭物理连接，避免不明锁状态回池；同实例重复调用不会叠加锁次数。
func (s *WorkerVersionStore) TryWorkerVersionLeadership(ctx context.Context) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.closed {
		return false, errors.New("worker version store closed")
	}
	if s.leader != nil {
		return true, nil
	}
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	locked, err := sqlcgen.New(connection).TryWorkerVersionLeadership(ctx)
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return false, workerStoreFailure(err)
	}
	if !locked {
		connection.Release()
		return false, nil
	}
	s.leader = connection
	return true, nil
}

// WithWorkerVersionHistoryLock 在 ctx 下取得本地门和 500 会话锁执行 callback，独立超时解锁。
// 解锁错误覆盖回调错误；失败关闭会话，不把仍可能持锁的连接归池。
func (s *WorkerVersionStore) WithWorkerVersionHistoryLock(ctx context.Context, callback func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.historyGate <- struct{}{}:
	}
	defer func() { <-s.historyGate }()
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	if err := q.LockWorkerVersionHistory(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return workerStoreFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if release := q.UnlockWorkerVersionHistory(cleanup); release != nil {
			_ = connection.Hijack().Close(cleanup)
			err = workerStoreFailure(release)
		}
	}()
	return callback()
}

// LatestWorkerVersion 在 ctx 下读取原降序历史；空表返回 nil，错误不转成首次安装。
func (s *WorkerVersionStore) LatestWorkerVersion(ctx context.Context) (*string, error) {
	rows, err := s.queries.LatestWorkerVersions(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0].Version, nil
}

// AppendWorkerVersion 在 ctx 下独立提交 version，并读取返回行；失败不删除此前已存在历史。
func (s *WorkerVersionStore) AppendWorkerVersion(ctx context.Context, version string) error {
	_, err := s.queries.AppendWorkerVersion(ctx, version)
	return workerStoreFailure(err)
}

// Close 在所有启动/调度工作退出后幂等释放长期锁；不关闭借用池或删除历史。
// 解锁失败强制关闭物理连接，确保不残留池内会话锁；同实例关闭后不能重新启动。
func (s *WorkerVersionStore) Close() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	if s.leader == nil {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlcgen.New(s.leader).UnlockWorkerVersionLeadership(cleanup); err != nil {
		_ = s.leader.Hijack().Close(cleanup)
		s.closeErr = workerStoreFailure(err)
	}
	s.leader.Release()
	s.leader = nil
	return s.closeErr
}
