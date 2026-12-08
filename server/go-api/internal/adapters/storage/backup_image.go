package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// recoveredImage 拥有唯一临时目录和格式；清理只针对本次创建的目录，绝不作用于NAS源文件。
type recoveredImage struct{ directory, path, extension string }

// cleanup 删除该对象拥有的临时目录及文件；重复调用安全。
func (r *recoveredImage) cleanup() error { return os.RemoveAll(r.directory) }

// recoveredImageFile 持有已打开恢复文件，Close同时关闭文件并精确清理本请求目录。
type recoveredImageFile struct {
	*os.File
	image      *recoveredImage
	once       sync.Once
	closeError error
}

// NativeFile 为进程内图像工具借用底层只读文件；调用者必须保持包装流存活并通过包装流 Close 清理。
func (f *recoveredImageFile) NativeFile() *os.File { return f.File }

// Close 允许HTTP正常结束/提前断连重复调用，返回第一次关闭或清理错误。
func (f *recoveredImageFile) Close() error {
	f.once.Do(func() { f.closeError = errors.Join(f.File.Close(), f.image.cleanup()) })
	return f.closeError
}

// materializeBackupImage 在ctx下从已鉴权path读取最多64MiB，按recipe恢复至私有临时文件；失败自行清理。
// 读取沿用精确登记/媒体根保护，并额外保留原实现对符号链接、非普通文件和大小的拒绝。
func (s *MediaFiles) materializeBackupImage(ctx context.Context, path string, recipe []byte) (*recoveredImage, error) {
	file, stat, err := s.OpenMedia(ctx, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || stat.Size > 64*1024*1024 || resolved != path {
		return nil, errors.New("Unsafe backup download source")
	}
	source, err := io.ReadAll(io.LimitReader(file, 64*1024*1024+1))
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	restored, err := domain.RestoreBackupImage(source, recipe)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "immich-backup-download-")
	if err != nil {
		return nil, err
	}
	image := &recoveredImage{directory: directory, extension: domain.BackupImageExtension(source)}
	image.path = filepath.Join(directory, "original."+image.extension)
	target, err := os.OpenFile(image.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = image.cleanup()
		return nil, err
	}
	_, writeErr := target.Write(restored)
	err = errors.Join(writeErr, target.Close(), ctx.Err())
	if err != nil {
		_ = image.cleanup()
		return nil, err
	}
	return image, nil
}

// OpenRecoveredMedia 返回path和recipe重建后的可定位流、实际信息与扩展名；流关闭即删除临时文件。
func (s *MediaFiles) OpenRecoveredMedia(ctx context.Context, path string, recipe []byte) (io.ReadSeekCloser, domain.MediaFileStat, string, error) {
	image, err := s.materializeBackupImage(ctx, path, recipe)
	if err != nil {
		return nil, domain.MediaFileStat{}, "", err
	}
	file, err := os.Open(image.path)
	if err != nil {
		_ = image.cleanup()
		return nil, domain.MediaFileStat{}, "", err
	}
	stat, err := file.Stat()
	if err != nil {
		_ = file.Close()
		_ = image.cleanup()
		return nil, domain.MediaFileStat{}, "", err
	}
	return &recoveredImageFile{File: file, image: image}, domain.MediaFileStat{Size: stat.Size(), ModifiedAt: stat.ModTime()}, image.extension, nil
}

var _ ports.RecoveredMediaReader = (*MediaFiles)(nil)
