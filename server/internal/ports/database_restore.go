package ports

import (
	"context"
	"io"
)

// DatabaseRestoreFiles 提供 backups 子根中的真实输入/恢复点临时输出；不接受任意绝对路径。
type DatabaseRestoreFiles interface {
	DatabaseBackupFiles
	CreateRestorePoint(ctx context.Context, name string) (io.WriteCloser, error)
	PublishRestorePoint(ctx context.Context, name string) error
	DiscardRestorePoint(ctx context.Context, name string) error
}

// DatabaseRestorer 获取数据库维护操作锁；未获锁返回 acquired=false，不启动第二次恢复。
type DatabaseRestorer interface {
	AcquireRestore(ctx context.Context) (operation RestoreOperation, acquired bool, err error)
}

// RestoreOperation 拥有维护锁连接；Restore 随 ctx 执行恢复，progress 仅报告原 task/分数，不能记录 SQL 内容。
// 调用者完成或失败后必须 Close 释放锁；回滚失败也返回错误而不宣称正常状态。
type RestoreOperation interface {
	Restore(ctx context.Context, name string, progress func(task string, value float64)) error
	Close() error
}
