//go:build linux

package main

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// lowerInventoryPriority 降低本进程 CPU 优先级并使用空闲磁盘调度；失败不以高优先级继续扫全库。
// 仅由专用 worker 显式调用，不调整 API、旧 worker 或其他进程。
func lowerInventoryPriority() error {
	// Linux nice/IO优先级按线程保存；固定当前线程并exec自身，让重建的全部Go线程继承优先级。
	// 仅设置当前线程然后继续运行会使调度切换后的实际扫描仍处于普通优先级。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, 15); err != nil {
		return errors.New("Cannot lower inventory CPU priority")
	}
	if _, _, err := syscall.Syscall(syscall.SYS_IOPRIO_SET, 1, 0, 3<<13); err != 0 {
		return errors.New("Cannot lower inventory I/O priority")
	}
	self, err := os.Executable()
	if err != nil {
		return errors.New("Inventory executable unavailable")
	}
	env := os.Environ()
	for i, value := range env {
		if strings.HasPrefix(value, "IMMICH_FORK_CONTENT_INVENTORY_LOW_PRIORITY=") {
			env[i] = "IMMICH_FORK_CONTENT_INVENTORY_LOW_PRIORITY=applied"
		}
	}
	return syscall.Exec(self, os.Args, env)
}
