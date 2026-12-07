package storage

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"strings"
)

// restorePointName 只允许程序生成的原恢复点前缀；用户上传文件名不能作为临时输出覆盖目标。
func restorePointName(name string) bool {
	return domain.ValidBackupName(name) && strings.HasPrefix(name, "restore-point-immich-db-backup-") && strings.HasSuffix(name, ".sql.gz")
}

// CreateRestorePoint 随 ctx 打开 name.tmp 输出，调用者拥有并关闭流；不创建 backups 挂载点。
func (s *MediaFiles) CreateRestorePoint(ctx context.Context, name string) (io.WriteCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !restorePointName(name) {
		return nil, os.ErrInvalid
	}
	root, e := s.backupRoot()
	if e != nil {
		return nil, e
	}
	defer root.Close()
	return root.OpenFile(name+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
}

// PublishRestorePoint 在 ctx 下原子发布已完整关闭的 name.tmp，不接收原片或任意路径。
func (s *MediaFiles) PublishRestorePoint(ctx context.Context, name string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if !restorePointName(name) {
		return os.ErrInvalid
	}
	root, e := s.backupRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	return root.Rename(name+".tmp", name)
}

// DiscardRestorePoint 删除本次 name.tmp；不存在幂等成功，不删除已发布恢复点。
func (s *MediaFiles) DiscardRestorePoint(ctx context.Context, name string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if !restorePointName(name) {
		return os.ErrInvalid
	}
	root, e := s.backupRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	e = root.Remove(name + ".tmp")
	if os.IsNotExist(e) {
		return nil
	}
	return e
}
