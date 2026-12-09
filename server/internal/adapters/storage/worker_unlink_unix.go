//go:build unix

package storage

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"log/slog"
	"os"
	"syscall"
)

// workerUnlinkError 保留底层 errno 供诊断，Error 使用原 Node fs.unlink 的代码/描述/路径格式。
type workerUnlinkError struct {
	path              string
	cause             error
	code, description string
}

// Error 返回与原 Linux Node 错误一致的 failedReason，不添加 Go PathError 包装前缀。
func (e *workerUnlinkError) Error() string {
	return fmt.Sprintf("%s: %s, unlink '%s'", e.code, e.description, e.path)
}

// Unwrap 返回原 errno/路径错误，允许调用层使用 errors.Is/As 而不解析字符串。
func (e *workerUnlinkError) Unwrap() error { return e.cause }

// workerFileError 将 err 转为原 Node/libuv 的文件错误；非 errno 错误原样返回，path 保留登记文本。
func workerFileError(path string, err error) error {
	if err == nil {
		return nil
	}
	var number syscall.Errno
	if !errors.As(err, &number) {
		return err
	}
	description := number.Error()
	switch number {
	case unix.EISDIR:
		description = "illegal operation on a directory"
	case unix.EBUSY:
		description = "resource busy or locked"
	case unix.EIO:
		description = "i/o error"
	case unix.ENAMETOOLONG:
		description = "name too long"
	case unix.ENFILE:
		description = "file table overflow"
	}
	return &workerUnlinkError{path: path, cause: err, code: unix.ErrnoName(number), description: description}
}

// WorkerFiles 实现原可信后台 FileDelete 的文件删除；没有目录扫描/递归能力，不提供 HTTP 调用入口。
// 内核路径解析及容器用户/挂载权限与原 fs.unlink 一致，包括外部库与中间目录链接。
type WorkerFiles struct{}

// UnlinkWorkerFile 按原进程工作目录解析 path 并执行精确 unlink，叶子符号链接只删除链接。
// ctx 取消时不开始新操作；ENOENT 只诊断，其他 errno 返回应用，由应用逐文件继续。
func (WorkerFiles) UnlinkWorkerFile(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := unix.Unlink(path)
	if errors.Is(err, os.ErrNotExist) {
		slog.Warn("File does not exist", "path", path)
		return nil
	}
	return workerFileError(path, err)
}
