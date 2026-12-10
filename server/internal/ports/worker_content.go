package ports

import "context"

// WorkerContentOriginalFiles 为只读原生工具提供逻辑原片的精确版本，不把共享代表文件当作用户原片。
// 未使用内容存储时返回原路径及空操作清理；调用者必须在所有工具完成后调用 cleanup。
type WorkerContentOriginalFiles interface {
	ResolveWorkerContentOriginal(ctx context.Context, path string) (resolved string, cleanup func() error, err error)
}
