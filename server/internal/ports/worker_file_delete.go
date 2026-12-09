package ports

import "context"

// WorkerFileDeletion 仅供可信内部 FileDelete 任务使用，路径来自既有任务/数据库，不作为通用 HTTP 文件接口。
// 路径可在外部库挂载中；隔离及写权限沿用 worker 容器用户/挂载，不能套用仅限派生图的 owner 根限制。
type WorkerFileDeletion interface {
	// UnlinkWorkerFile 在 ctx 下删除精确 path 的文件/叶子链接，不能递归删除目录；ENOENT 沿用忽略策略。
	UnlinkWorkerFile(ctx context.Context, path string) error
}
