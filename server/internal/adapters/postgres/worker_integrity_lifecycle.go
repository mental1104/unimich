package postgres

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// WorkerIntegrityLeadership 持有原67会话锁；调用方先停止所有调度，再Close，最后关闭借用pool。
type WorkerIntegrityLeadership struct {
	pool     *pgxpool.Pool
	mutex    sync.Mutex
	leader   *pgxpool.Conn
	closed   bool
	closeErr error
}

// NewWorkerIntegrityLeadership 借用角色pool，不连接或争锁；长期锁需要独立于业务查询的连接预算。
func NewWorkerIntegrityLeadership(pool *pgxpool.Pool) *WorkerIntegrityLeadership {
	return &WorkerIntegrityLeadership{pool: pool}
}

// Try 在ctx允许的时间内尝试原67领导权；成功持有到Close，重复调用不叠加会话锁计数。
func (s *WorkerIntegrityLeadership) Try(ctx context.Context) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.closed {
		return false, errors.New("worker integrity leadership closed")
	}
	if s.leader != nil {
		return true, nil
	}
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	locked, err := sqlcgen.New(connection).TryWorkerIntegrityLeadership(ctx)
	if err != nil {
		// 查询取消时服务端可能已经获锁，不能把不确定的会话放回业务池。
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

// Close 幂等释放67锁；解锁失败或锁丢失时关闭物理连接，不关闭借用pool。
func (s *WorkerIntegrityLeadership) Close() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	if s.leader == nil {
		return nil
	}
	connection := s.leader
	s.leader = nil
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unlocked, err := sqlcgen.New(connection).UnlockWorkerIntegrityLeadership(cleanup)
	if err != nil || !unlocked {
		if err == nil {
			err = errors.New("worker integrity leadership lost")
		}
		s.closeErr = errors.Join(workerStoreFailure(err), connection.Hijack().Close(cleanup))
		return s.closeErr
	}
	connection.Release()
	return nil
}
