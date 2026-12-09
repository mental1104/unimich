package storage

import (
	"context"
	"errors"
	"io"
	"os"
)

// WorkerMetadataMotionFiles 仅执行调用方已选择的原片范围和派生路径，不注册目录扫描或清理原片。
type WorkerMetadataMotionFiles struct{}

// ReadWorkerMetadataMotion 在ctx下从path的position读取至多length字节，短读保留Node零填充buffer语义。
func (WorkerMetadataMotionFiles) ReadWorkerMetadataMotion(ctx context.Context, path string, position, length int64) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if position < 0 || length < 0 || uint64(length) > uint64(^uint(0)>>1) {
		return nil, errors.New("invalid motion read range")
	}
	file, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	buffer := make([]byte, int(length))
	_, e = file.ReadAt(buffer, position)
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, e
	}
	return buffer, ctx.Err()
}

// WorkerMetadataMotionExists 沿原F_OK将不存在/访问失败均返回false，不把该检查变成读取权限检查。
func (WorkerMetadataMotionFiles) WorkerMetadataMotionExists(ctx context.Context, path string) bool {
	if ctx.Err() != nil {
		return false
	}
	_, e := os.Stat(path)
	return e == nil
}

// WriteWorkerMetadataMotion 在ctx下沿原createFile写入派生视频；权限0666受宿主umask影响，不修改其他路径。
func (WorkerMetadataMotionFiles) WriteWorkerMetadataMotion(ctx context.Context, path string, data []byte) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	return os.WriteFile(path, data, 0666)
}

// EnsureWorkerFolders 在ctx下复用原StorageCore父目录创建，不增加额外工具容器。
func (WorkerMetadataMotionFiles) EnsureWorkerFolders(ctx context.Context, path string) error {
	return (WorkerFileMigrationFiles{}).EnsureWorkerFolders(ctx, path)
}
