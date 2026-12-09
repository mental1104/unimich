//go:build linux

package storage

import (
	"os"
	"syscall"
	"time"
)

// workerMigrationAccessTime 从Linux stat取真实访问时间，info必须来自os.Stat，不改变文件或时间。
func workerMigrationAccessTime(info os.FileInfo) time.Time {
	stat := info.Sys().(*syscall.Stat_t)
	return time.Unix(stat.Atim.Sec, stat.Atim.Nsec)
}

// workerMigrationUnlinkDirectory 保留原unlink目录的EISDIR错误，而不是os.Remove的空目录删除语义。
func workerMigrationUnlinkDirectory(path string) error {
	return &os.PathError{Op: "unlink", Path: path, Err: syscall.EISDIR}
}
