package panorama

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"os"
	"strings"
)

// Backend 将缓存与固定的本服务可执行文件绑定，不暴露HTTP可选命令入口。
type Backend struct {
	*Files
	executable string
}

// NewBackend 持有根目录配置并固定自己的可执行文件；不创建缓存目录或启动编码。
func NewBackend(root string) (*Backend, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	return &Backend{Files: NewFiles(root), executable: exe}, nil
}

// StartRender 在ctx内等待原启动确认，stream选择固定HLS/MP4模式；已开始的渲染拥有独立生命周期。
func (b *Backend) StartRender(ctx context.Context, p domain.PanoramaReference, stream bool, position float64) (domain.PanoramaState, error) {
	mode := "mp4"
	if stream {
		mode = "hls"
	}
	return b.Files.Start(ctx, p, mode, position, b.executable)
}

// Open 在ctx下打开已验证缓存文件，name空表示MP4，其余只能是固定TS名；流由HTTP调用方关闭。
func (f *Files) Open(ctx context.Context, p domain.PanoramaReference, name string) (io.ReadSeekCloser, domain.MediaFileStat, error) {
	if e := ctx.Err(); e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	var file string
	var e error
	if name == "" {
		file, e = f.Output(p)
	} else {
		file, e = f.StreamFile(p, name)
		if e == nil && !strings.HasSuffix(name, ".ts") {
			e = errors.New("invalid stream media")
		}
	}
	if e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	stream, e := os.Open(file)
	if e != nil {
		return nil, domain.MediaFileStat{}, e
	}
	info, e := stream.Stat()
	if e != nil || info.IsDir() {
		_ = stream.Close()
		if e == nil {
			e = errors.New("cache file not found")
		}
		return nil, domain.MediaFileStat{}, e
	}
	return stream, domain.MediaFileStat{Size: info.Size(), ModifiedAt: info.ModTime()}, nil
}
