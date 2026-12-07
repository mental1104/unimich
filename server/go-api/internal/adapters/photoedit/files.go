// Package photoedit 管理独立后期工作台文件和报告边界，不访问图库、模型或数据库。
package photoedit

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Files 借用管理员配置的独立Root；构造不验证目录存在，保持原GET只要求绝对配置路径的顺序。
type Files struct{ Root string }

var pathIdentity = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

// path 将数据库中的ownerID/id和应用选择的name定位到Root；不接受路径分隔符或目录跳转。
func (s *Files) path(ownerID, id, name string) (string, error) {
	if !filepath.IsAbs(s.Root) || !pathIdentity.MatchString(ownerID) || !pathIdentity.MatchString(id) || name == "" || filepath.Base(name) != name || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return "", errors.New("invalid photo edit file identity")
	}
	return filepath.Join(s.Root, ownerID, id, name), nil
}

// Report 在ctx下读取既有ownerID/id报告；语法或Schema损坏原样失败，不能自动恢复分析或伪造空报告。
func (s *Files) Report(ctx context.Context, ownerID, id string) (json.RawMessage, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	path, e := s.path(ownerID, id, "report.json")
	if e != nil {
		return nil, e
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	return NormalizeReport(raw)
}

// File 在ctx下打开应用选择的固定name；先核验普通文件，再转移流所有权，不支持目录下载。
func (s *Files) File(ctx context.Context, ownerID, id, name string) (io.ReadSeekCloser, domain.MediaFileStat, error) {
	if e := ctx.Err(); e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	path, e := s.path(ownerID, id, name)
	if e != nil {
		return nil, domain.MediaFileStat{}, ports.ErrNotFound
	}
	file, e := os.Open(path)
	if e != nil {
		return nil, domain.MediaFileStat{}, ports.ErrNotFound
	}
	info, e := file.Stat()
	if e != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, domain.MediaFileStat{}, ports.ErrNotFound
	}
	return file, domain.MediaFileStat{Size: info.Size(), ModifiedAt: info.ModTime()}, nil
}

var _ ports.PhotoEditFiles = (*Files)(nil)
