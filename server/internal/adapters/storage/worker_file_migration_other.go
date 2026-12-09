//go:build !linux && !darwin

package storage

import (
	"os"
	"syscall"
	"time"
)

// workerMigrationAccessTime 对尚未实现的stat平台返回缺失标记，由调用者明确报错，不静默损坏文件时间。
func workerMigrationAccessTime(info os.FileInfo) time.Time {
	return time.Time{}
}

// workerMigrationUnlinkDirectory 在非Linux编译中同样保留目录拒绝，不递归删除。
func workerMigrationUnlinkDirectory(path string) error {
	return &os.PathError{Op: "unlink", Path: path, Err: syscall.EISDIR}
}
