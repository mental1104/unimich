//go:build darwin

package storage

import (
	"os"
	"syscall"
	"time"
)

// workerMigrationAccessTime 从Darwin stat取原访问时间，不用修改时间替代；不代表整个仓库Darwin构建已通过。
func workerMigrationAccessTime(info os.FileInfo) time.Time {
	stat := info.Sys().(*syscall.Stat_t)
	return time.Unix(stat.Atimespec.Sec, stat.Atimespec.Nsec)
}

// workerMigrationUnlinkDirectory 保留原unlink拒绝目录的语义，不递归删除。
func workerMigrationUnlinkDirectory(path string) error {
	return &os.PathError{Op: "unlink", Path: path, Err: syscall.EISDIR}
}
