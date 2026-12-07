package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoFilesystem 是原管理员文件浏览能力；调用前必须通过管理员门禁，不受媒体资源读取权限替代。
type FutoFilesystem interface {
	// FutoFileListing 在 ctx 下读取 path，保留相对路径与符号链接语义；根目录失败返回错误，单项 stat 失败则省略该项。
	FutoFileListing(context.Context, string) (domain.FutoFilesystemListing, error)
}
