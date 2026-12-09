//go:build linux

package main

import (
	"errors"
	"syscall"
)

// lowerInventoryPriority 降低本进程 CPU 优先级并使用空闲磁盘调度；失败不以高优先级继续扫全库。
// 仅由专用 worker 显式调用，不调整 API、旧 worker 或其他进程。
func lowerInventoryPriority() error {
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, 15); err != nil {
		return errors.New("Cannot lower inventory CPU priority")
	}
	if _, _, err := syscall.Syscall(syscall.SYS_IOPRIO_SET, 1, 0, 3<<13); err != 0 {
		return errors.New("Cannot lower inventory I/O priority")
	}
	return nil
}
