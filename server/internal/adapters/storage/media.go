package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MediaFiles 的写入和普通读取使用 os.Root；外部读取另校验数据库精确登记路径，资源权限由应用先检查。
type MediaFiles struct {
	content  ports.ContentPathStore
	objects  *ContentFiles
	external ports.ExternalMediaAccess
	root     *os.Root
	location string
}

// UseContentReader 为所有已鉴权原片消费者接入版本读取；禁用新写入后仍保留该读取能力。
func (s *MediaFiles) UseContentReader(store ports.ContentPathStore, objects *ContentFiles) {
	s.content, s.objects = store, objects
}

// NewMediaFiles 打开已存在的 location 根目录并绑定 external 登记检查；错误时不创建或替换挂载点。
func NewMediaFiles(location string, external ports.ExternalMediaAccess) (*MediaFiles, error) {
	if !filepath.IsAbs(location) {
		return nil, errors.New("media location must be absolute")
	}
	root, e := os.OpenRoot(location)
	if e != nil {
		return nil, e
	}
	return &MediaFiles{root: root, location: filepath.Clean(location), external: external}, nil
}

// Close 回收本适配器拥有的根目录句柄；调用者必须先停止接受请求。
func (s *MediaFiles) Close() error { return s.root.Close() }

// Stage 在 ctx 控制下把 reader 流写入 ownerID 的随机新文件，name 只作显示，extension/typeName 已验证。
func (s *MediaFiles) Stage(ctx context.Context, ownerID, name, extension, typeName string, reader io.Reader) (domain.StagedMedia, error) {
	if e := ctx.Err(); e != nil {
		return domain.StagedMedia{}, e
	}
	if strings.ContainsAny(ownerID, "/\\") || len(ownerID) != 36 || strings.ContainsAny(extension, "/\\") || !strings.HasPrefix(extension, ".") {
		return domain.StagedMedia{}, errors.New("invalid media path component")
	}
	raw := make([]byte, 16)
	if _, e := rand.Read(raw); e != nil {
		return domain.StagedMedia{}, e
	}
	raw[6] = (raw[6] & 15) | 64
	raw[8] = (raw[8] & 63) | 128
	id := fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
	folder := filepath.Join("upload", ownerID, id[:2], id[2:4])
	if e := s.root.MkdirAll(folder, 0755); e != nil {
		return domain.StagedMedia{}, e
	}
	relative := filepath.Join(folder, id+extension)
	file, e := s.root.OpenFile(relative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if e != nil {
		return domain.StagedMedia{}, e
	}
	keep := false
	defer func() {
		file.Close()
		if !keep {
			_ = s.root.Remove(relative)
		}
	}()
	evidence, e := domain.InspectUploadStream(ctx, io.TeeReader(reader, file))
	size := evidence.Size
	if e != nil {
		return domain.StagedMedia{}, e
	}
	if e = ctx.Err(); e != nil {
		return domain.StagedMedia{}, e
	}
	if size == 0 {
		return domain.StagedMedia{}, &domain.Fault{Kind: domain.Invalid, Message: "File is empty"}
	}
	if e = file.Close(); e != nil {
		return domain.StagedMedia{}, e
	}
	keep = true
	return domain.StagedMedia{Path: filepath.Join(s.location, relative), Name: name, Type: typeName, Size: size, Hash: evidence.FileSHA1, Evidence: &evidence}, nil
}

// relative 将本请求 file 的绝对路径限制到 upload 子树，返回受 os.Root 保护的相对路径。
func (s *MediaFiles) relative(file domain.StagedMedia) (string, error) {
	path, e := filepath.Rel(s.location, file.Path)
	if e != nil || !filepath.IsLocal(path) || !strings.HasPrefix(path, "upload"+string(filepath.Separator)) {
		return "", errors.New("invalid staged media path")
	}
	return path, nil
}

// Discard 在 ctx 尚有效时删除本次 file，不接受根目录外或非上传子树路径。
func (s *MediaFiles) Discard(ctx context.Context, file domain.StagedMedia) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	path, e := s.relative(file)
	if e != nil {
		return e
	}
	e = s.root.Remove(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}

// SetTimes 在 ctx 尚有效时更新新 file 的时间，modified 来自已验证上传 DTO。
func (s *MediaFiles) SetTimes(ctx context.Context, file domain.StagedMedia, modified time.Time) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	path, e := s.relative(file)
	if e != nil {
		return e
	}
	return s.root.Chtimes(path, time.Now(), modified)
}

var _ ports.MediaFiles = (*MediaFiles)(nil)

// OpenMedia 在 ctx 下只读打开已获资源权限的 path；普通文件受 os.Root 约束，根外须精确登记为外部媒体；返回流归调用者关闭。
func (s *MediaFiles) OpenMedia(ctx context.Context, path string) (io.ReadSeekCloser, domain.MediaFileStat, error) {
	if e := ctx.Err(); e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	if s.content != nil {
		version, err := s.content.ContentForPath(ctx, path)
		if err != nil {
			return nil, domain.MediaFileStat{}, err
		}
		if version != nil {
			stream, err := s.objects.OpenVersion(ctx, version.Binding.Object, version.Binding.Evidence)
			return stream, domain.MediaFileStat{Size: version.Binding.Evidence.Size, ModifiedAt: version.ModifiedAt}, err
		}
	}
	relative, e := filepath.Rel(s.location, path)
	var file *os.File
	if e != nil || !filepath.IsLocal(relative) {
		// 外部库原片先由应用校验资源身份，再查数据库的精确已登记路径；上传写入仍严格使用 os.Root。
		if s.external == nil || !filepath.IsAbs(path) {
			return nil, domain.MediaFileStat{}, errors.New("media path outside configured root")
		}
		allowed, err := s.external.RegisteredExternalMedia(ctx, path)
		if err != nil {
			return nil, domain.MediaFileStat{}, err
		}
		if !allowed {
			return nil, domain.MediaFileStat{}, errors.New("external media is not registered")
		}
		file, e = os.Open(path)
	} else {
		file, e = s.root.Open(relative)
	}
	if e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	info, e := file.Stat()
	if e != nil {
		file.Close()
		return nil, domain.MediaFileStat{}, e
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, domain.MediaFileStat{}, errors.New("media path is not a regular file")
	}
	return file, domain.MediaFileStat{Size: info.Size(), ModifiedAt: info.ModTime()}, nil
}

var _ ports.MediaReader = (*MediaFiles)(nil)
