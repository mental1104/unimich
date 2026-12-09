package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"sync"
	"time"
)

// WorkerLibraryLifecycleStore 拥有原1337领导会话，库查询复用IdentityStore；不关闭借用pool。
type WorkerLibraryLifecycleStore struct {
	*IdentityStore
	mutex    sync.Mutex
	leader   *pgxpool.Conn
	closed   bool
	closeErr error
}

// NewWorkerLibraryLifecycleStore 构造不抢锁；调用方为长期会话和普通查询保留足够连接。
func NewWorkerLibraryLifecycleStore(pool *pgxpool.Pool) *WorkerLibraryLifecycleStore {
	return &WorkerLibraryLifecycleStore{IdentityStore: NewIdentityStore(pool)}
}

// TryWorkerLibraryLifecycleLeadership 只尝试原1337会话锁一次，成功持有到Close，重复调用不叠加重入次数。
func (s *WorkerLibraryLifecycleStore) TryWorkerLibraryLifecycleLeadership(ctx context.Context) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.closed {
		return false, errors.New("library lifecycle store closed")
	}
	if s.leader != nil {
		return true, nil
	}
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	locked, err := sqlcgen.New(connection).TryWorkerLibraryLifecycleLeadership(ctx)
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Hijack().Close(cleanup)
		return false, err
	}
	if !locked {
		connection.Release()
		return false, nil
	}
	s.leader = connection
	return true, nil
}

// Close 在cron/watch已停止后释放原1337；未知锁状态移出池并物理关闭，不让带锁会话返回共享连接池。
func (s *WorkerLibraryLifecycleStore) Close() error {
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
	unlocked, err := sqlcgen.New(s.leader).ReleaseWorkerLibraryLifecycleLeadership(cleanup)
	if err != nil || !unlocked {
		if err == nil {
			err = errors.New("library lifecycle leadership lock missing")
		}
		s.closeErr = errors.Join(err, s.leader.Hijack().Close(cleanup))
	} else {
		s.leader.Release()
	}
	s.leader = nil
	return s.closeErr
}
