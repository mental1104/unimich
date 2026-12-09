package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerUserDirectories 只为数据库快照计算原五类用户目录，不提供请求指定路径或全库清理入口。
// location 为进程明确配置的媒体根；叶子软链接只移除链接，外部库不属于这五类目录。
type WorkerUserDirectories struct {
	location string
	removal  *workerDirectoryRemoval
}

// NewWorkerUserDirectories 校验绝对 location 并返回无资源句柄的目录适配器，不创建或扫描目录。
func NewWorkerUserDirectories(location string) (*WorkerUserDirectories, error) {
	if !filepath.IsAbs(location) {
		return nil, errors.New("worker media location must be absolute")
	}
	return &WorkerUserDirectories{location: location, removal: newWorkerDirectoryRemoval()}, nil
}

// RemoveWorkerUserFolder 在 ctx 有效时按原 folder 与 user.storageLabel/id 选择单个目录并递归删除。
// 缺失目录成功；原可重试 errno 最多额外 5 次，间隔 100ms 线性增加；取消阻止下一次尝试。
func (s *WorkerUserDirectories) RemoveWorkerUserFolder(ctx context.Context, user ports.WorkerDeletingUser, folder ports.WorkerUserFolder) error {
	switch folder {
	case ports.WorkerUserLibrary, ports.WorkerUserUpload, ports.WorkerUserProfile, ports.WorkerUserThumbnails, ports.WorkerUserEncodedVideo:
	default:
		return errors.New("invalid worker user folder")
	}
	name := user.ID
	if folder == ports.WorkerUserLibrary && user.StorageLabel != nil && *user.StorageLabel != "" {
		name = *user.StorageLabel
	}
	path := filepath.Join(s.location, string(folder), name)
	// 原 promises.rm 先验证 lstat，force 仅忽略 ENOENT；其余初始错误不进入 rimraf 重试。
	if _, err := s.removal.lstat(ctx, path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return workerDirectoryFailure("lstat", path, err)
	}
	return s.removal.remove(ctx, path)
}
