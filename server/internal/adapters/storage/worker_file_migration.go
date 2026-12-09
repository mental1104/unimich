package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// WorkerFileMigrationFiles 操作数据库明确引用的派生路径，不持有句柄、不遍历或改写原片目录。
type WorkerFileMigrationFiles struct{}

// EnsureWorkerFolders 按原existsSync/mkdirSync语义创建path的父目录；已有非目录也留给后续rename处理。
func (WorkerFileMigrationFiles) EnsureWorkerFolders(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parent := filepath.Dir(path)
	if _, err := os.Stat(parent); err == nil {
		return nil
	}
	return os.MkdirAll(parent, 0o777)
}

// WorkerMigrationExists 在ctx下沿F_OK跟随链接，所有文件系统错误均为false，取消单独传播。
func (WorkerFileMigrationFiles) WorkerMigrationExists(ctx context.Context, path string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, err := os.Stat(path)
	return err == nil, ctx.Err()
}

// RenameWorkerFile 在ctx有效时执行原rename覆盖语义，EXDEV交由应用选择复制恢复。
func (WorkerFileMigrationFiles) RenameWorkerFile(ctx context.Context, old, next string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(old, next)
}

// CopyWorkerFile 将old复制至next并保留原模式；关闭所有自有句柄，错误不擅自删除源文件。
func (WorkerFileMigrationFiles) CopyWorkerFile(ctx context.Context, old, next string) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := os.Open(old)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return &os.PathError{Op: "copyfile", Path: old, Err: syscall.EISDIR}
	}
	target, err := os.OpenFile(next, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() {
		if err := target.Close(); result == nil {
			result = err
		}
		// 原fs.copyFile在目标已打开后失败会尽力移除目标；不把半份文件留作完成的派生文件。
		if result != nil {
			_ = os.Remove(next)
		}
	}()
	if err = target.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	buffer := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := source.Read(buffer)
		if n > 0 {
			if _, err = target.Write(buffer[:n]); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// StatWorkerFile 在ctx下跟随链接读取真实大小、atime/mtime；缺失及权限错误原样返回。
func (WorkerFileMigrationFiles) StatWorkerFile(ctx context.Context, path string) (ports.WorkerMigrationStat, error) {
	if err := ctx.Err(); err != nil {
		return ports.WorkerMigrationStat{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return ports.WorkerMigrationStat{}, err
	}
	access := workerMigrationAccessTime(info)
	if access.IsZero() {
		return ports.WorkerMigrationStat{}, errors.New("file access time is unavailable on this platform")
	}
	return ports.WorkerMigrationStat{Size: info.Size(), AccessTime: access, ModTime: info.ModTime()}, ctx.Err()
}

// SetWorkerFileTimes 在ctx下恢复原atime/mtime，不使用当前时间覆盖源属性。
func (WorkerFileMigrationFiles) SetWorkerFileTimes(ctx context.Context, path string, access, modified time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Chtimes(path, access, modified)
}

// UnlinkWorkerFile 沿原unlink忽略ENOENT，拒绝目录且不递归；ctx取消不继续删除。
func (WorkerFileMigrationFiles) UnlinkWorkerFile(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return workerMigrationUnlinkDirectory(path)
	}
	err = os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// RemoveWorkerEmptyDirectories 只删除path以下的空子目录；链接不跟随，根目录即使为空也保留。
func (f WorkerFileMigrationFiles) RemoveWorkerEmptyDirectories(ctx context.Context, path string) error {
	return f.removeEmpty(ctx, path, false)
}

// removeEmpty 对各子分支并行执行并收束；读取错误传播，最终rmdir错误只记录，与原已开始工作统一排空。
func (f WorkerFileMigrationFiles) removeEmpty(ctx context.Context, path string, self bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	var work sync.WaitGroup
	failures := make(chan error, len(entries))
	for _, entry := range entries {
		work.Add(1)
		go func(name string) {
			defer work.Done()
			if err := f.removeEmpty(ctx, filepath.Join(path, name), true); err != nil {
				failures <- err
			}
		}(entry.Name())
	}
	work.Wait()
	close(failures)
	for err := range failures {
		return err
	}
	if !self {
		return nil
	}
	entries, err = os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		if err = os.Remove(path); err != nil {
			slog.Warn("Unable to remove migrated empty directory", "error", err)
		}
	}
	return ctx.Err()
}
