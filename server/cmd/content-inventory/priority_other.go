//go:build !linux

package main

import "errors"

// lowerInventoryPriority 对非 Linux 的显式低优先级启动返回错误；其他 CLI 功能保持可编译。
func lowerInventoryPriority() error {
	return errors.New("Low-priority inventory worker requires Linux")
}
