package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
)

// WebFiles 只读启动时冻结的公开前端目录；不读取媒体库、配置秘密或用户文件。
type WebFiles interface {
	// WebIndex 返回启动时的index.html副本；不存在时为空，保持原页面回退行为。
	WebIndex() []byte
	// WebFind 按已解码pathname及原压缩扩展优先级查缓存；不创建文件或按请求访问任意目录。
	WebFind(pathname string, extensions []string) (domain.WebFile, bool)
	// OpenWeb 在ctx下打开已登记file，返回由调用者关闭的流；不再扫描或更新启动缓存。
	OpenWeb(ctx context.Context, file domain.WebFile) (io.ReadSeekCloser, error)
}

// NikonDecoder 独立于公开静态资源，登录校验后只允许打开部署提供的固定解码器和配方目录。
type NikonDecoder interface {
	OpenNikonDecoder(ctx context.Context) (io.ReadSeekCloser, error)
	OpenNikonRecipes(ctx context.Context) (io.ReadSeekCloser, error)
}
