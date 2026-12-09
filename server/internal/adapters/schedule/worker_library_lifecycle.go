package schedule

import (
	"context"
	"time"
)

// WorkerLibraryLifecycleCron 复用已实现的原cron4日期/DST与关闭收束机制，为Library提供独立拥有者。
type WorkerLibraryLifecycleCron struct{ schedule *WorkerDatabaseBackupSchedule }

// NewWorkerLibraryLifecycleCron 构造不创建timer或任务；clock=nil沿用本地当前时间。
func NewWorkerLibraryLifecycleCron(clock func() time.Time) *WorkerLibraryLifecycleCron {
	return &WorkerLibraryLifecycleCron{NewWorkerDatabaseBackupSchedule(clock)}
}

// ConfigureWorkerLibraryLifecycle 保留原LibraryScan表达式和启动开关，不共享backupDatabase计时器实例。
func (s *WorkerLibraryLifecycleCron) ConfigureWorkerLibraryLifecycle(ctx context.Context, expression string, enabled bool, tick func(context.Context) error) error {
	return s.schedule.ConfigureWorkerDatabaseBackup(ctx, expression, enabled, tick)
}

// Close 停止未来Library tick并等待已启动任务，不关闭借用队列或数据库。
func (s *WorkerLibraryLifecycleCron) Close() error { return s.schedule.Close() }
