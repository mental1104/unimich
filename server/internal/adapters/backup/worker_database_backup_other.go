//go:build !linux

package backup

import "runtime"

// workerBackupParallelism 在非Linux开发平台使用Go可用CPU数量，不引用Linux专用affinity系统调用。
func workerBackupParallelism() int { return runtime.NumCPU() }
