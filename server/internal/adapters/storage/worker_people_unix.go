//go:build unix

package storage

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// WorkerPersonFiles 删除数据库实际返回的人物派生图，接受旧文件名，不沿用面向 API 的 UUID v4 命名限制。
// 目录能力限制为 location 下对应 owner 的 thumbs；仅 unlink 文件/链接，绝不递归删除目录。
// 当前 worker 目标为 NAS Unix 容器，错误描述与冻结 Linux Node/libuv 一致。
type WorkerPersonFiles struct {
	root     *os.Root
	location string
}

// NewWorkerPersonFiles 打开已存在的绝对 location；返回对象拥有目录句柄，调用者在任务结束后 Close。
func NewWorkerPersonFiles(location string) (*WorkerPersonFiles, error) {
	if !filepath.IsAbs(location) {
		return nil, errors.New("worker media location must be absolute")
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return nil, err
	}
	return &WorkerPersonFiles{root: root, location: filepath.Clean(location)}, nil
}

// Close 回收派生图根目录句柄；调用前必须等所有已开始的 unlink 结束。
func (s *WorkerPersonFiles) Close() error { return s.root.Close() }

// RemovePersonThumbnail 仅处理从已删除人物版本取得的 owner/group/path，空路径/ENOENT 沿用原忽略策略。
// ctx 取消时不发起新的文件操作；相对 path 按进程工作目录解析，与原 fs.unlink 一致。
// 安全打开父目录后对其句柄 unlinkat，不跟随叶子符号链接，也不会像 os.Remove 那样删除空目录。
func (s *WorkerPersonFiles) RemovePersonThumbnail(ctx context.Context, owner, group, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if path == "" {
		return nil
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(s.location, absolute)
	prefix := filepath.Join("thumbs", owner) + string(filepath.Separator)
	if err != nil || group == "" || owner == "" || owner == "." || owner == ".." || filepath.Base(owner) != owner || !filepath.IsLocal(relative) || !strings.HasPrefix(relative, prefix) {
		return errors.New("person thumbnail path outside owned derivatives")
	}
	// 按 owner 再缩小能力根，阻止中间 symlink 越过用户边界；父路径若是文件则由 unlinkat 返回真实 ENOTDIR。
	ownerRoot, err := s.root.OpenRoot(filepath.Join("thumbs", owner))
	if err == nil {
		defer ownerRoot.Close()
		var parent *os.File
		parent, err = ownerRoot.Open(filepath.Dir(strings.TrimPrefix(relative, prefix)))
		if err == nil {
			defer parent.Close()
			if err := ctx.Err(); err != nil {
				return err
			}
			err = unix.Unlinkat(int(parent.Fd()), filepath.Base(relative), 0)
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		slog.Warn("Person thumbnail does not exist", "path", path)
		return nil
	}
	return workerFileError(path, err)
}
