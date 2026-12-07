package ports

import "context"

// FutoRestoreState 只提供恢复点临时目录及原 statePath 合并拷贝，不更换数据库或安装身份。
type FutoRestoreState interface {
	// TemporaryRestoreDirectory 创建原 yucca 前缀私有目录；与原版一样不传文件系统取消信号，由独立清理回收。
	TemporaryRestoreDirectory(context.Context) (string, error)
	// CopyRestoredState 将 temporary/restoredPath 递归合并至实际 statePath，过滤 .sqlite3；与原无 signal cp 一样不打断拷贝。
	// 不是目录替换或事务：遇错保留已复制部分，符号链接与原 cp 默认行为一致。
	CopyRestoredState(context.Context, string, string) error
}
