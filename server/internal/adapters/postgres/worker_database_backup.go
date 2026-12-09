package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"sync"
	"time"
)

// WorkerDatabaseBackupStore 借用pool并持有原42领导权的专属会话；角色应先关闭cron再关闭本对象。
type WorkerDatabaseBackupStore struct {
	*IdentityStore
	mutex    sync.Mutex
	leader   *pgxpool.Conn
	closed   bool
	closeErr error
}

// NewWorkerDatabaseBackupStore 不争抢锁或读数据库；调用方为长期锁及并发业务保留至少两个池连接。
func NewWorkerDatabaseBackupStore(pool *pgxpool.Pool) *WorkerDatabaseBackupStore {
	return &WorkerDatabaseBackupStore{IdentityStore: NewIdentityStore(pool)}
}

// WorkerDatabaseBackupVersion 在ctx下执行原SHOW server_version，不查询客户端工具版本或使用缓存。
func (s *WorkerDatabaseBackupStore) WorkerDatabaseBackupVersion(ctx context.Context) (string, error) {
	value, err := s.queries.RestorePostgresVersion(ctx)
	return value, workerStoreFailure(err)
}

// TryWorkerDatabaseBackupLeadership 在ctx下尝试42锁，成功持有会话到Close；重复调用不叠加可重入锁次数。
// 不确定锁状态移出池并物理关闭，不能把带会话锁的连接释放给普通业务。
func (s *WorkerDatabaseBackupStore) TryWorkerDatabaseBackupLeadership(ctx context.Context) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.closed {
		return false, errors.New("worker database backup store closed")
	}
	if s.leader != nil {
		return true, nil
	}
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	locked, err := sqlcgen.New(connection).TryWorkerDatabaseBackupLeadership(ctx)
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

// Close 在cron/作业停止后幂等释放原42锁，不关闭借用pool；解锁失败同步关闭不确定会话。
func (s *WorkerDatabaseBackupStore) Close() error {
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
	if err := sqlcgen.New(s.leader).UnlockWorkerDatabaseBackupLeadership(cleanup); err != nil {
		_ = s.leader.Hijack().Close(cleanup)
		s.closeErr = workerStoreFailure(err)
	}
	s.leader.Release()
	s.leader = nil
	return s.closeErr
}
