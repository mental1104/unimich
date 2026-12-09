package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerLease 持有原后台共享会话锁；Check/Close 由监督循环串行调用，不与健康请求共用连接。
// 只有全部消费者实际退出后才 Close，避免恢复在旧任务仍写库时越过租约。
type WorkerLease struct {
	shared, discard bool
	connection      *pgxpool.Conn
	queries         *sqlcgen.Queries
	once            sync.Once
	closeErr        error
}

// workerOperationAvailable 在同一会话检查维护键与 621 锁，未知/损坏状态返回错误而非冒充可运行。
func workerOperationAvailable(ctx context.Context, q *sqlcgen.Queries) (bool, error) {
	raw, err := q.ServerMetadata(ctx, "maintenance-mode")
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if err == nil {
		var state domain.MaintenanceState
		if err := json.Unmarshal(raw, &state); err != nil {
			return false, err
		}
		if state.Active {
			return false, nil
		}
	}
	available, err := q.RestoreTryLock(ctx)
	if err != nil || !available {
		return false, err
	}
	if err := q.RestoreUnlock(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// AcquireWorkerLease 在 ctx 下按原维护/621/共享锁顺序取得专属连接；nil,nil 表示当前应暂停。
// 再次核对状态关闭检查与取锁之间的窗口，不执行 schema 创建或数据库迁移。
func AcquireWorkerLease(ctx context.Context, pool *pgxpool.Pool) (result *WorkerLease, err error) {
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	lease := &WorkerLease{connection: connection, queries: sqlcgen.New(connection)}
	acquired := false
	defer func() {
		if !acquired {
			lease.discard = err != nil
			_ = lease.Close()
		}
	}()
	available, err := workerOperationAvailable(ctx, lease.queries)
	if err != nil || !available {
		return nil, err
	}
	locked, err := lease.queries.TryWorkerSharedLease(ctx)
	if err != nil || !locked {
		return nil, err
	}
	lease.shared = true
	available, err = workerOperationAvailable(ctx, lease.queries)
	if err != nil || !available {
		return nil, err
	}
	acquired = true
	return lease, nil
}

// Check 只在持有共享租约的同一连接上核对维护与恢复状态，失联必须停止消费。
func (l *WorkerLease) Check(ctx context.Context) (bool, error) {
	available, err := workerOperationAvailable(ctx, l.queries)
	if err != nil {
		l.discard = true
	}
	return available, err
}

// Close 只回收本租约，重复调用安全；释放失败关闭物理连接，绝不把会话锁泄漏回池中。
func (l *WorkerLease) Close() error {
	l.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if l.discard {
			l.closeErr = l.connection.Conn().Close(ctx)
		} else if l.shared {
			released, err := l.queries.ReleaseWorkerSharedLease(ctx)
			if err != nil || !released {
				_ = l.connection.Conn().Close(ctx)
				if err == nil {
					err = errors.New("worker shared lease was not held")
				}
				l.closeErr = err
			}
		}
		l.connection.Release()
	})
	return l.closeErr
}
