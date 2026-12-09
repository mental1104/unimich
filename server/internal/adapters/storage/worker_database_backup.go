package storage

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// workerDatabaseBackupOutput 对齐原createWriteStream(flush:true)，拥有文件流，成功和失败关闭均先尝试Sync。
type workerDatabaseBackupOutput struct{ *os.File }

// Close 先刷新再关闭自有文件，即使Sync失败也关闭；返回首个真实错误，不发布半份备份。
func (w *workerDatabaseBackupOutput) Close() error {
	syncErr := w.Sync()
	closeErr := w.File.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// CreateWorkerDatabaseDump 在ctx下复用精确name.tmp/0666/覆盖语义，增加原fsync关闭；不创建备份根。
func (s *MediaFiles) CreateWorkerDatabaseDump(ctx context.Context, name string) (io.WriteCloser, error) {
	output, err := s.CreateDatabaseDump(ctx, name)
	if err != nil {
		return nil, err
	}
	return &workerDatabaseBackupOutput{output.(*os.File)}, nil
}

// WorkerDatabaseBackupFiles 复用媒体根的备份文件操作，修正worker顺序unlink对ENOENT的原幂等语义。
// 只借用MediaFiles，调用方在停止本角色后关闭媒体根；不改现有API/FUTO清理实现。
type WorkerDatabaseBackupFiles struct{ *MediaFiles }

// NewWorkerDatabaseBackupFiles 借用media已有根句柄，不创建目录或备份文件。
func NewWorkerDatabaseBackupFiles(media *MediaFiles) *WorkerDatabaseBackupFiles {
	return &WorkerDatabaseBackupFiles{media}
}

// DeleteDatabaseDumpFiles 在ctx下逐项unlink原routine/failed名字，ENOENT继续；目录拒绝且不递归，其他失败立即停止。
func (s *WorkerDatabaseBackupFiles) DeleteDatabaseDumpFiles(ctx context.Context, names []string) error {
	root, err := s.backupRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if filepath.Base(name) != name || !domain.RoutineBackupName(name) && !domain.FailedBackupName(name) {
			return os.ErrInvalid
		}
		stat, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if stat.IsDir() {
			return &os.PathError{Op: "unlink", Path: filepath.Join(s.location, "backups", name), Err: syscall.EISDIR}
		}
		if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
