package selection

import (
	"os"
	"syscall"
)

// macOS 的 SMB 目录缓存可能漏掉按需生成的 UUID。直接只读打开，禁止跟随符号链接和等待管道。
func openReference(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
