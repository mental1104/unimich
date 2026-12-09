package ports

import "context"

// WorkerExifConcurrency 限制角色内共享ExifTool池的在途命令；不包含独立原始标签备份池。
// Acquire等待名额时响应ctx取消，成功返回的释放函数须在工具实际退出后调用。
type WorkerExifConcurrency interface {
	Acquire(ctx context.Context) (release func(), err error)
}
