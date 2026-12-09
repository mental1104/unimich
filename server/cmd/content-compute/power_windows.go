//go:build windows

package main

import (
	"errors"
	"runtime"
	"syscall"
)

// preventComputeSleep 在当前固定OS线程请求临时防休眠；返回清理函数必须在同线程调用。
// 请求仅在进程生命周期内有效，不改电源计划、不阻止用户显式关机或休眠。
func preventComputeSleep() (func(), error) {
	runtime.LockOSThread()
	state := syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	result, _, _ := state.Call(0x80000001)
	if result == 0 {
		runtime.UnlockOSThread()
		return nil, errors.New("Temporary execution state unavailable")
	}
	// 显式结束时撤销本线程的请求；异常退出也由Windows自动回收。
	return func() { _, _, _ = state.Call(0x80000000); runtime.UnlockOSThread() }, nil
}
