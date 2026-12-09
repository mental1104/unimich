package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// WorkerStorageBootstrapFiles 仅写固定系统.immich标记；拒绝marker链接/非普通文件，避免检查过程触及真实资产。
type WorkerStorageBootstrapFiles struct{}

// StorageBootstrapExists 沿原existsSync跟随候选链接，文件系统错误作为不存在，取消单独传播。
func (WorkerStorageBootstrapFiles) StorageBootstrapExists(ctx context.Context, path string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, err := os.Stat(path)
	return err == nil, ctx.Err()
}

// CreateStorageBootstrapMount 沿原mkdirSync/wx语义建立父目录与初始标记，EEXIST交由业务跳过创建后继续验证。
func (WorkerStorageBootstrapFiles) CreateStorageBootstrapMount(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parent := filepath.Dir(path)
	if _, err := os.Stat(parent); err != nil {
		if err = os.MkdirAll(parent, 0777); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0666)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

// ReadStorageBootstrapMount 实际读取完整标记而不保存内容；读错误/close错误使启动检查失败。
func (WorkerStorageBootstrapFiles) ReadStorageBootstrapMount(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	stat, err := file.Stat()
	if err == nil && !stat.Mode().IsRegular() {
		err = errors.New("mount marker must be a regular file")
	}
	if err == nil {
		_, err = io.Copy(io.Discard, workerLibraryReader{ctx, file})
	}
	return errors.Join(err, file.Close())
}

// WriteStorageBootstrapMount 保留原r+从开头覆盖但不截断行为，不创建已丢失标记，也不跟随marker符号链接。
func (WorkerStorageBootstrapFiles) WriteStorageBootstrapMount(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	stat, err := file.Stat()
	if err == nil && !stat.Mode().IsRegular() {
		err = errors.New("mount marker must be a regular file")
	}
	if err == nil {
		_, err = file.Write(data)
	}
	return errors.Join(err, file.Close())
}
