package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// HLSFiles 只读原 worker 会话目录；自定义 tempDir 为显式配置边界，不放开任意服务器路径。
type HLSFiles struct {
	root   *os.Root
	prefix string
}

// NewHLSFiles 打开 mediaRoot 或绝对 tempDir；不创建目录/迁移，不覆盖原 worker 文件。
func NewHLSFiles(mediaRoot, tempDir string) (*HLSFiles, error) {
	base, prefix := mediaRoot, "encoded-video"
	if tempDir != "" {
		if !filepath.IsAbs(tempDir) {
			return nil, errors.New("HLS temp directory must be absolute")
		}
		base, prefix = tempDir, ""
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		return nil, e
	}
	return &HLSFiles{root, prefix}, nil
}

// Close 关闭本适配器拥有的根目录句柄，必须在 HTTP 请求结束后执行。
func (s *HLSFiles) Close() error { return s.root.Close() }

// relativeHLS 只接受已认证身份与校验后的会话/档位/文件名，再做一层端口边界检查。
func (s *HLSFiles) relativeHLS(ownerID, sessionID string, variant int, filename string) (string, error) {
	for _, id := range []string{ownerID, sessionID} {
		if len(id) != 36 || strings.ContainsAny(id, "./\\") {
			return "", errors.New("invalid HLS identity")
		}
	}
	if variant < 0 || filename != "init.mp4" && !regexp.MustCompile(`^seg_\d+\.m4s$`).MatchString(filename) {
		return "", errors.New("invalid HLS file")
	}
	return filepath.Join(s.prefix, ownerID, sessionID[:2], sessionID[2:4], sessionID, strconv.Itoa(variant), filename), nil
}

// OpenHLS 在 ctx 有效时打开指定会话文件，返回实际 stat；调用者拥有流并负责关闭。
func (s *HLSFiles) OpenHLS(ctx context.Context, ownerID, sessionID string, variant int, filename string) (domain.HLSFile, error) {
	if e := ctx.Err(); e != nil {
		return domain.HLSFile{}, e
	}
	path, e := s.relativeHLS(ownerID, sessionID, variant, filename)
	if e != nil {
		return domain.HLSFile{}, e
	}
	file, e := s.root.Open(path)
	if e != nil {
		return domain.HLSFile{}, e
	}
	stat, e := file.Stat()
	if e != nil || !stat.Mode().IsRegular() {
		_ = file.Close()
		if e == nil {
			e = errors.New("HLS file is not regular")
		}
		return domain.HLSFile{}, e
	}
	return domain.HLSFile{Stream: file, Stat: domain.MediaFileStat{Size: stat.Size(), ModifiedAt: stat.ModTime()}}, nil
}

// ReadyHLS 检查原 worker 是否已原子公开缓存；nonempty 仅用于 init，检查间删除/无权限均返回 false。
func (s *HLSFiles) ReadyHLS(ctx context.Context, ownerID, sessionID string, variant int, filename string, nonempty bool) bool {
	file, e := s.OpenHLS(ctx, ownerID, sessionID, variant, filename)
	if e != nil {
		return false
	}
	defer file.Stream.Close()
	return !nonempty || file.Stat.Size > 0
}
