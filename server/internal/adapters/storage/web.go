package storage

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/text/unicode/norm"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// WebFiles 拥有公开构建目录句柄和启动缓存；同一代只读，关闭由API生命周期负责。
type WebFiles struct {
	root  *os.Root
	index []byte
	files map[string]domain.WebFile
}

// NewWebFiles 扫描root的公开文件并缓存真实大小/mtime，隐藏文件沿原sirv规则跳过，.well-known除外。
// 根不存在时保留空回退；已有根不可读取则失败，不把配置故障伪装为完整Web可用。
func NewWebFiles(root string) (*WebFiles, error) {
	files := &WebFiles{files: map[string]domain.WebFile{}}
	handle, e := os.OpenRoot(root)
	if os.IsNotExist(e) {
		return files, nil
	}
	if e != nil {
		return nil, e
	}
	files.root = handle
	e = fs.WalkDir(handle.FS(), ".", func(name string, entry fs.DirEntry, failure error) error {
		if failure != nil {
			return failure
		}
		if name == "." {
			return nil
		}
		// HE 解码器及配方仅经登录路由提供，禁止压缩副本或误放在公开目录的同名文件进入索引。
		if entry.IsDir() && name == ".nikon" {
			return fs.SkipDir
		}
		switch strings.ToLower(entry.Name()) {
		case "recipes-v1.json", "recipes-v1.json.gz", "recipes-v1.json.br", "he-v1.wasm", "he-v1.wasm.gz", "he-v1.wasm.br":
			return nil
		}
		// 原totalist先遍历再过滤文件；隐藏父目录中的.well-known资源仍须按原例外保留。
		if entry.IsDir() {
			return nil
		}
		allowed := strings.Contains(filepath.ToSlash(name), ".well-known/")
		if !allowed {
			for _, part := range strings.Split(filepath.ToSlash(name), "/") {
				if strings.HasPrefix(part, ".") && part != ".well-known" {
					return nil
				}
			}
		}
		if entry.IsDir() {
			return nil
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		public := "/" + norm.NFC.String(strings.ReplaceAll(filepath.ToSlash(name), "\\", "/"))
		files.files[public] = domain.WebFile{Key: name, Name: public, Size: info.Size(), ModifiedAt: info.ModTime()}
		return nil
	})
	if e != nil {
		handle.Close()
		return nil, e
	}
	files.index, _ = handle.ReadFile("index.html")
	return files, nil
}

// Close 回收本代公开根句柄；不能在正在处理的请求结束前调用。
func (s *WebFiles) Close() error {
	if s.root != nil {
		return s.root.Close()
	}
	return nil
}

// WebIndex 返回独立字节，防止HTML元信息渲染修改下一次请求的模板。
func (s *WebFiles) WebIndex() []byte { return append([]byte(nil), s.index...) }

// WebFind 保留原uri与uri/index交错、压缩扩展优先级；不自动补.html或重定向目录。
func (s *WebFiles) WebFind(pathname string, extensions []string) (domain.WebFile, bool) {
	uri := strings.TrimSuffix(pathname, "/")
	for _, extension := range extensions {
		suffix := ""
		if extension != "" {
			suffix = "." + extension
		}
		for _, name := range []string{uri + suffix, uri + "/index" + suffix} {
			if uri == "" && name == suffix {
				continue
			}
			if file, ok := s.files[name]; ok {
				return file, true
			}
		}
	}
	return domain.WebFile{}, false
}

// OpenWeb 在ctx下只打开启动时登记且未被篡改的file.Key；流所有权交给调用方，原片目录不可进入。
func (s *WebFiles) OpenWeb(ctx context.Context, file domain.WebFile) (io.ReadSeekCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	known, ok := s.files[file.Name]
	if !ok || known.Key != file.Key || s.root == nil {
		return nil, errors.New("unknown public web file")
	}
	return s.root.Open(file.Key)
}

var _ ports.WebFiles = (*WebFiles)(nil)

// OpenNikonDecoder 复用构建目录的受限句柄，只访问固定路径，不接收客户端文件名。
func (s *WebFiles) OpenNikonDecoder(ctx context.Context) (io.ReadSeekCloser, error) {
	return s.openNikon(ctx, ".nikon/he-v1.wasm")
}

func (s *WebFiles) OpenNikonRecipes(ctx context.Context) (io.ReadSeekCloser, error) {
	return s.openNikon(ctx, ".nikon/recipes-v1.json")
}

func (s *WebFiles) openNikon(ctx context.Context, name string) (io.ReadSeekCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.root == nil {
		return nil, ports.ErrNotFound
	}
	f, err := s.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ports.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}
