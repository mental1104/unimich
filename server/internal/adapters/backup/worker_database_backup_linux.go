//go:build linux

package backup

import (
	"golang.org/x/sys/unix"
	"runtime"
)

// workerBackupParallelism 每次读取当前进程affinity，沿原availableParallelism动态行为；内核读取失败退回Go启动快照。
func workerBackupParallelism() int {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err == nil && set.Count() > 0 {
		return set.Count()
	}
	return runtime.NumCPU()
}
