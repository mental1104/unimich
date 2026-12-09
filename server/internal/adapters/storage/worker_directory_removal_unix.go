//go:build unix

// 根据 Node.js internal/fs/rimraf.js 的 Unix 算法改写；新增上下文取消与在途操作收束。
// 原版权与许可证见 runtime/notices/node-rimraf/NOTICE、LICENSE.node、LICENSE.rimraf。

package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// workerDirectoryError 使用原 Node 的 syscall/path 文本，同时保留底层 errno 供分类和重试。
type workerDirectoryError struct {
	operation string
	file      *workerUnlinkError
}

// Error 返回原 Linux Node fs.rm 的失败文本，不添加 Go PathError 或上层目录包装。
func (e *workerDirectoryError) Error() string {
	return fmt.Sprintf("%s: %s, %s '%s'", e.file.code, e.file.description, e.operation, e.file.path)
}

// Unwrap 保留原错误链；错误字符串不参与重试分类。
func (e *workerDirectoryError) Unwrap() error { return e.file }

// workerDirectoryFailure 为 operation/path 的原始 err 规范化 Node 文本；取消等非 errno 错误原样返回。
func workerDirectoryFailure(operation, path string, err error) error {
	var file *workerUnlinkError
	normalized := workerFileError(path, err)
	if !errors.As(normalized, &file) {
		return normalized
	}
	if errors.Is(err, unix.ELOOP) {
		file.description = "too many symbolic links encountered"
	}
	return &workerDirectoryError{operation, file}
}

// workerDirectoryRemoval 按冻结 Node 24 internal/fs/rimraf 的 Unix 路径递归删除，拥有四个并发文件操作槽。
// 所有启动的子项均在返回前收束，避免 worker 释放租约后仍写文件；ctx 取消阻止新操作及重试。
// primitive 字段仅用于同包故障测试；生产构造固定使用真实系统调用，不提供运行时注册入口。
type workerDirectoryRemoval struct {
	gate          chan struct{}
	stat          func(string) (os.FileInfo, error)
	read          func(string) ([]os.DirEntry, error)
	unlink, rmdir func(string) error
	wait          func(context.Context, time.Duration) error
}

// newWorkerDirectoryRemoval 固定真实 I/O 和原 100ms 递增重试时钟，不接收任意删除回调。
func newWorkerDirectoryRemoval() *workerDirectoryRemoval {
	return &workerDirectoryRemoval{gate: make(chan struct{}, 4), stat: os.Lstat, read: os.ReadDir, unlink: unix.Unlink, rmdir: unix.Rmdir, wait: waitWorkerRemovalRetry}
}

// waitWorkerRemovalRetry 等待 delay 或 ctx 取消，nil 表示可开始下一次尝试；无忙轮询。
func waitWorkerRemovalRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// enter 取得一个系统调用槽，ctx 已取消时即使槽可用也拒绝；调用者必须调用 leave。
func (r *workerDirectoryRemoval) enter(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			r.leave()
			return err
		}
		return nil
	}
}

// leave 归还本次系统调用槽；不跨递归等待持槽，避免目录与子项互相等待。
func (r *workerDirectoryRemoval) leave() { <-r.gate }

// lstat 在 ctx 下读取 path 的叶子属性，不跟随叶子符号链接。
func (r *workerDirectoryRemoval) lstat(ctx context.Context, path string) (os.FileInfo, error) {
	if err := r.enter(ctx); err != nil {
		return nil, err
	}
	defer r.leave()
	return r.stat(path)
}

// operation 在 ctx 下执行 path 的 unlink/rmdir 原语并转换失败文本，fn 仅来自固定原语字段。
func (r *workerDirectoryRemoval) operation(ctx context.Context, operation, path string, fn func(string) error) error {
	if err := r.enter(ctx); err != nil {
		return err
	}
	defer r.leave()
	return workerDirectoryFailure(operation, path, fn(path))
}

// remove 逐节点执行原 rimraf 及最多五次线性延迟重试；ENOENT 最终视为成功，其他错误保持身份。
func (r *workerDirectoryRemoval) remove(ctx context.Context, path string) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := r.once(ctx, path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt >= 5 || !retryWorkerDirectoryRemoval(err) {
			return err
		}
		if err := r.wait(ctx, time.Duration(attempt+1)*100*time.Millisecond); err != nil {
			return err
		}
	}
}

// once 对 path 先 lstat，再按原 Unix rimraf 分派；stat 非 ENOENT 错误仍尝试 unlink。
func (r *workerDirectoryRemoval) once(ctx context.Context, path string) error {
	info, err := r.lstat(ctx, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil && info.IsDir() {
		return r.directory(ctx, path, nil)
	}
	err = r.operation(ctx, "unlink", path, r.unlink)
	if errors.Is(err, unix.EISDIR) || errors.Is(err, unix.EPERM) {
		return r.directory(ctx, path, err)
	}
	return err
}

// directory 先 rmdir；非空/EEXIST/EPERM 时清理子项，ENOTDIR 返回原 unlink 错误（原值可为 nil）。
func (r *workerDirectoryRemoval) directory(ctx context.Context, path string, original error) error {
	err := r.operation(ctx, "rmdir", path, r.rmdir)
	if errors.Is(err, unix.ENOTDIR) {
		return original
	}
	if !errors.Is(err, unix.ENOTEMPTY) && !errors.Is(err, unix.EEXIST) && !errors.Is(err, unix.EPERM) {
		return err
	}
	if err := r.enter(ctx); err != nil {
		return err
	}
	entries, readErr := r.read(path)
	r.leave()
	if readErr != nil {
		return workerDirectoryFailure("scandir", path, readErr)
	}
	// 原 fs.rm 对同层子项并行处理；保留其他已启动子项的副作用，不遇首错就取消它们。
	var tasks sync.WaitGroup
	var first error
	var mutex sync.Mutex
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			mutex.Lock()
			if first == nil {
				first = err
			}
			mutex.Unlock()
			break
		}
		tasks.Add(1)
		go func(name string) {
			defer tasks.Done()
			if err := r.remove(ctx, path+string(os.PathSeparator)+name); err != nil {
				mutex.Lock()
				if first == nil {
					first = err
				}
				mutex.Unlock()
			}
		}(entry.Name())
	}
	tasks.Wait()
	if first != nil {
		return first
	}
	return r.operation(ctx, "rmdir", path, r.rmdir)
}

// retryWorkerDirectoryRemoval 与原 Unix rimraf 的五种可重试 errno 一致，不重试 EACCES/ENOTDIR。
func retryWorkerDirectoryRemoval(err error) bool {
	for _, code := range []syscall.Errno{syscall.EBUSY, syscall.EMFILE, syscall.ENFILE, syscall.ENOTEMPTY, syscall.EPERM} {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}
