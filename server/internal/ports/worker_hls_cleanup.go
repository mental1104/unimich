package ports

import (
	"context"
	"time"
)

// WorkerExpiredHLSSession 是原过期会话和所属资产连接查询的只读结果，不接收任务 payload 指定目录。
type WorkerExpiredHLSSession struct{ ID, OwnerID string }

// WorkerHLSCleanupStore 持有原 850 会话锁，查询过期记录及逐会话独立提交删除，不开启全批事务。
// callback 仅在 ctx 下取得锁后执行，退出前必须等所有已启动的文件/数据库操作结束。
type WorkerHLSCleanupStore interface {
	WithWorkerHLSCleanupLock(ctx context.Context, callback func() error) error
	ExpiredWorkerHLSSessions(ctx context.Context, now time.Time) ([]WorkerExpiredHLSSession, error)
	DeleteWorkerHLSSession(ctx context.Context, id string) error
}

// WorkerHLSDirectories 仅删除数据库筛选出的 session 缓存目录，不扫描长期 encoded-video 或原片。
type WorkerHLSDirectories interface {
	RemoveWorkerHLSSessionDirectory(ctx context.Context, session WorkerExpiredHLSSession) error
}
