//go:build !windows

package main

// preventComputeSleep 在非Windows平台不改电源状态；Mac沿用外部会话级caffeinate。
// 返回的空清理函数可统一defer调用，不持有线程或系统资源。
func preventComputeSleep() (func(), error) {
	return func() {}, nil
}
