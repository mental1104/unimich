package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"time"
)

// workerGate 区分后台退出与维护操作完成两个会话锁，不持久化任何安装或任务标识。
type workerGate bool

const (
	// backgroundGate 对应启动器持有的共享后台租约。
	backgroundGate workerGate = true
	// maintenanceGate 对应上游维护操作 621。
	maintenanceGate workerGate = false
)

// WaitMicroservicesStopped 在 ctx 下等待全部兼容后台退出；取得独占锁后立即释放，不占用维护操作锁。
func (s *IdentityStore) WaitMicroservicesStopped(ctx context.Context) error {
	return s.waitWorkerGate(ctx, backgroundGate)
}

// WaitMaintenanceComplete 在 ctx 下等待原 621 操作完成；正常 API 使用，内部恢复健康探针不能等待自己的锁。
func (s *IdentityStore) WaitMaintenanceComplete(ctx context.Context) error {
	return s.waitWorkerGate(ctx, maintenanceGate)
}

// waitWorkerGate 在同一租用连接上取得并释放 gate；取消也用独立短超时回收，释放失败关闭连接防止池中锁泄漏。
func (s *IdentityStore) waitWorkerGate(ctx context.Context, gate workerGate) (err error) {
	connection, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	q := sqlcgen.New(connection)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var release error
		if gate == backgroundGate {
			release = q.ReleaseMicroservicesGate(cleanup)
		} else {
			release = q.RestoreUnlock(cleanup)
		}
		if release != nil {
			_ = connection.Conn().Close(cleanup)
			if err == nil {
				err = release
			}
		}
	}()
	if gate == backgroundGate {
		return q.WaitMicroservicesStopped(ctx)
	}
	return q.WaitMaintenanceComplete(ctx)
}
