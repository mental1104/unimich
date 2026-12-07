package ports

import (
	"context"
	"io"
)

// FutoDatabaseDumpFiles 限定程序生成的日常数据库备份临时流/发布/清理，不接收任意媒体路径。
type FutoDatabaseDumpFiles interface {
	// CreateDatabaseDump 在 ctx 下打开 name.tmp，调用者关闭流；完整写完后才可 PublishDatabaseDump。
	CreateDatabaseDump(context.Context, string) (io.WriteCloser, error)
	// PublishDatabaseDump 在 ctx 下原子将已关闭的 name.tmp 发布为同名日常备份；失败不承诺发布。
	PublishDatabaseDump(context.Context, string) error
	// DiscardDatabaseDump 仅删除本次 name.tmp，保留已经发布的文件。
	DiscardDatabaseDump(context.Context, string) error
	// DatabaseDumpNames 返回实际 backups 目录的全部名称，供原日常/失败备份规则筛选。
	DatabaseDumpNames(context.Context) ([]string, error)
	// DeleteDatabaseDumpFiles 按给定顺序 unlink 原日常或失败备份名，不递归删除目录，部分失败立即返回。
	DeleteDatabaseDumpFiles(context.Context, []string) error
}

// FutoDatabaseDump 使用原安装数据库配置执行真实导出；连接密码不进入路径、argv 或日志。
type FutoDatabaseDump interface {
	// Dump 在 ctx 下导出并发布原日常文件，返回可写入快照标签的绝对路径；失败回收本次临时文件。
	Dump(context.Context) (string, error)
	// Cleanup 在 ctx 下按原 keepLastAmount 的数组 slice 语义保留备份；不删除上传或恢复点文件。
	Cleanup(context.Context, float64) error
}
