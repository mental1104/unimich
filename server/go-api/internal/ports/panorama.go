package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
)

// PanoramaCache 仅操作已授权引用的私有缓存，不接收任意HTTP文件路径；编码在独立Go进程中执行。
type PanoramaCache interface {
	// Locate 在ctx下读取授权id/input的源指纹；version由服务端固定，失败不创建缓存。
	Locate(ctx context.Context, id, input, version string) (domain.PanoramaReference, error)
	// Inspect 在ctx下查询引用p的MP4状态，不启动生成。
	Inspect(ctx context.Context, p domain.PanoramaReference) (domain.PanoramaState, error)
	// InspectStream 在ctx下查询p已提交窗口的可播状态。
	InspectStream(ctx context.Context, p domain.PanoramaReference) (domain.PanoramaState, error)
	// StreamStatus 在ctx下读取p的原公共状态及可选时长。
	StreamStatus(ctx context.Context, p domain.PanoramaReference) (domain.PanoramaStreamStatus, error)
	// StartRender 显式启动p的固定模式，ctx只约束确认等待，position只用于有界HLS请求。
	StartRender(ctx context.Context, p domain.PanoramaReference, stream bool, position float64) (domain.PanoramaState, error)
	// StreamFile 验证p/name并返回固定缓存路径，不打开或生成文件。
	StreamFile(p domain.PanoramaReference, name string) (string, error)
	// Playlist 在ctx下读取p/name已提交代的UTF-8清单。
	Playlist(ctx context.Context, p domain.PanoramaReference, name string) (string, error)
	// Touch 在ctx下续期p的MP4访问时间，保留原Date精度mtime。
	Touch(ctx context.Context, p domain.PanoramaReference) error
	// TouchStream 在ctx下续期p的HLS访问标记，不更改原片。
	TouchStream(ctx context.Context, p domain.PanoramaReference) error
	// Open 在ctx下打开p的固定TS名或空名MP4；返回流必须由调用者关闭。
	Open(ctx context.Context, p domain.PanoramaReference, name string) (io.ReadSeekCloser, domain.MediaFileStat, error)
}

// BrowserAgentParser 只提取原浏览器/系统名字及版本，不保存原始User-Agent或执行请求提供的代码。
type BrowserAgentParser interface {
	// Parse 在ctx下解析ua并返回允许的四字段，取消后不得污染下一请求的解析状态。
	Parse(ctx context.Context, ua string) (domain.BrowserAgent, error)
}
