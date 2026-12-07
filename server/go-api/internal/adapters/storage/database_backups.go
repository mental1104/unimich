package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// backupRoot 借用媒体根下已存在的 backups 目录句柄；不创建挂载点，调用者负责 Close。
func (s *MediaFiles) backupRoot() (*os.Root, error) { return s.root.OpenRoot("backups") }

// ListBackups 在 ctx 下读取原目录和 stat，保留 uploaded 分组比较器、逆序及原时区字段。
func (s *MediaFiles) ListBackups(ctx context.Context) ([]domain.DatabaseBackup, error) {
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
	if e != nil {
		return nil, e
	}
	// Node 的 libuv scandir 向 readdir 提供字节序排序，不能沿用 Go 的文件系统原始目录顺序。
	sort.Strings(names)
	valid := []string{}
	for _, name := range names {
		if domain.ValidBackupName(name) {
			valid = append(valid, name)
		}
	}
	// 原比较器跨 uploaded 边界恒返回正数，不将其改写为新产品排序规则。
	c := collate.New(language.English)
	sort.SliceStable(valid, func(i, j int) bool {
		if strings.HasPrefix(valid[i], "uploaded-") != strings.HasPrefix(valid[j], "uploaded-") {
			return false
		}
		return c.CompareString(valid[i], valid[j]) < 0
	})
	zone := os.Getenv("TZ")
	if zone == "" {
		zone = "UTC"
	}
	out := make([]domain.DatabaseBackup, 0, len(valid))
	for i := len(valid) - 1; i >= 0; i-- {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		stat, err := root.Stat(valid[i])
		if err != nil {
			return nil, err
		}
		out = append(out, domain.DatabaseBackup{Filename: valid[i], Filesize: stat.Size(), Timezone: zone})
	}
	return out, nil
}

// WriteBackup 在 ctx 下以原覆盖写入语义保存 name/data；路径只接受应用生成的安全文件名。
func (s *MediaFiles) WriteBackup(ctx context.Context, name string, data []byte) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	root, e := s.backupRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	if !domain.ValidBackupName(name) || filepath.Base(name) != name {
		return os.ErrInvalid
	}
	file, e := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
	if e != nil {
		return e
	}
	_, e = file.Write(data)
	closeErr := file.Close()
	if e != nil {
		return e
	}
	return closeErr
}

// OpenBackup 在 ctx 下返回 name 的只读流及 stat；流在子根句柄关闭后仍由调用者拥有。
func (s *MediaFiles) OpenBackup(ctx context.Context, name string) (io.ReadSeekCloser, domain.MediaFileStat, error) {
	if e := ctx.Err(); e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	root, e := s.backupRoot()
	if e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	defer root.Close()
	if !domain.ValidBackupName(name) {
		return nil, domain.MediaFileStat{}, os.ErrInvalid
	}
	file, e := root.Open(name)
	if e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	stat, e := file.Stat()
	if e != nil || stat.IsDir() {
		file.Close()
		return nil, domain.MediaFileStat{}, os.ErrInvalid
	}
	return file, domain.MediaFileStat{Size: stat.Size(), ModifiedAt: stat.ModTime()}, nil
}

// DeleteBackups 在 ctx 下尝试全部 names，保留原 Promise.all 的部分成功语义；ENOENT 幂等成功，不递归删除目录。
func (s *MediaFiles) DeleteBackups(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	root, e := s.backupRoot()
	if e != nil {
		return e
	}
	defer root.Close()
	var first error
	for _, name := range names {
		if e = ctx.Err(); e != nil {
			return e
		}
		if !domain.ValidBackupName(name) {
			return os.ErrInvalid
		}
		stat, err := root.Stat(name)
		if err == nil && stat.IsDir() {
			err = os.ErrInvalid
		}
		if err == nil {
			err = root.Remove(name)
		}
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		if first == nil {
			first = err
		}
	}
	return first
}
