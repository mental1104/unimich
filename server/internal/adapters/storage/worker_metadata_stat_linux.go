//go:build linux

package storage

import (
	"golang.org/x/sys/unix"
	"time"
)

// workerMetadataBirthTime 读取Linux实际STATX_BTIME；无支持时返回零值，不以ctime假冒出生时间。
func workerMetadataBirthTime(path string) time.Time {
	var stat unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BTIME, &stat) != nil || stat.Mask&unix.STATX_BTIME == 0 {
		return time.Time{}
	}
	return time.Unix(stat.Btime.Sec, int64(stat.Btime.Nsec))
}
