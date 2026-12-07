package storage

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// CreateDatabaseDump 在 ctx 下打开原日常 name 的精确临时输出，调用者拥有流；不创建 backups 挂载目录。
func (s *MediaFiles) CreateDatabaseDump(ctx context.Context, name string) (io.WriteCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !domain.RoutineBackupName(name) || filepath.Base(name) != name {
		return nil, os.ErrInvalid
	}
	root, e := s.backupRoot()
	if e != nil {
		return nil, e
	}
	defer root.Close()
	return root.OpenFile(name+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
}

// PublishDatabaseDump 在 ctx 下原子发布完整关闭的 name.tmp；不覆盖任意用户指定文件名。
func (s *MediaFiles) PublishDatabaseDump(ctx context.Context, name string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if !domain.RoutineBackupName(name) || filepath.Base(name) != name {
		return os.ErrInvalid
	}
	root, e := s.backupRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	return root.Rename(name+".tmp", name)
}

// DiscardDatabaseDump 在 ctx 下只回收本轮 name.tmp；已发布文件保留，不存在幂等成功。
func (s *MediaFiles) DiscardDatabaseDump(ctx context.Context, name string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if !domain.RoutineBackupName(name) || filepath.Base(name) != name {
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

// DatabaseDumpNames 在 ctx 下真实枚举 backups 的原名称并按 Node readdir 字节序返回；不读取 SQL 内容。
func (s *MediaFiles) DatabaseDumpNames(ctx context.Context) ([]string, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	root, e := s.backupRoot()
	if e != nil {
		return nil, e
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	names, e := dir.Readdirnames(-1)
	sort.Strings(names)
	return names, e
}

// DeleteDatabaseDumpFiles 在 ctx 下顺序删除 names；每项必须是原日常/失败备份名，目录拒绝而非递归删除。
func (s *MediaFiles) DeleteDatabaseDumpFiles(ctx context.Context, names []string) error {
	root, e := s.backupRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	for _, name := range names {
		if e = ctx.Err(); e != nil {
			return e
		}
		if filepath.Base(name) != name || !domain.RoutineBackupName(name) && !domain.FailedBackupName(name) {
			return os.ErrInvalid
		}
		stat, e := root.Lstat(name)
		if e != nil {
			return e
		}
		if stat.IsDir() {
			return os.ErrInvalid
		}
		if e = root.Remove(name); e != nil {
			return e
		}
	}
	return nil
}
