package storage

import (
	"context"
	"os"
	"path/filepath"
)

// WorkerWorkflowFiles 只访问调用方指定的安装文件；目录项不递归、不追随目录符号链接。
type WorkerWorkflowFiles struct{}

// ReadWorkerWorkflowFile 在 ctx 下读取安装路径；保留缺失/权限错误，不把坏清单替换成空插件。
func (WorkerWorkflowFiles) ReadWorkerWorkflowFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// WorkerWorkflowDirectories 沿原 readdir 返回的顺序选择直接子目录，返回绝对/相对性与输入一致的路径。
func (WorkerWorkflowFiles) WorkerWorkflowDirectories(ctx context.Context, folder string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			out = append(out, filepath.Join(folder, entry.Name()))
		}
	}
	return out, nil
}
