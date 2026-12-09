package storage

import (
	"context"
	"golang.org/x/sys/unix"
)

// WorkerSidecarFiles 只为 worker 探测已有数据库候选路径，不持有根句柄，不创建/删除文件。
type WorkerSidecarFiles struct{}

// WorkerSidecarReadable 在 ctx 有效时按原 fs.access(R_OK) 跟随链接并检查实际 UID 可读性。
// path 来自资产快照及其候选；包括目录可读的原行为，所有文件系统错误均为 false，取消为 ctx.Err()。
func (WorkerSidecarFiles) WorkerSidecarReadable(ctx context.Context, path string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	ok := unix.Access(path, unix.R_OK) == nil
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return ok, nil
}
