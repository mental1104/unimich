package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"time"
)

// UserImageStore 只访问已持久化的用户头像引用；图片转换和文件清理分别由媒体端口和原 worker 负责。
type UserImageStore interface {
	// UserByID 在 ctx 下返回未删除用户，未知用户返回 ErrNotFound。
	UserByID(context.Context, string) (domain.User, error)
	// SetUserProfileImage 在 ctx 下更新 id 的 path/changedAt，返回真实用户；空 path 清除引用，不删除文件。
	SetUserProfileImage(ctx context.Context, id, path string, changedAt time.Time) (domain.User, error)
}

// UserImagePolicy 从当前有效配置读取原 thumbnail 与颜色空间，ctx 取消必须传到配置来源。
type UserImagePolicy interface {
	ProfileImageOptions(context.Context) (domain.ProfileImageOptions, error)
}

// UserImageFiles 只处理本请求新建的头像文件和原生转换，不写用户引用，也不直接删除旧头像。
type UserImageFiles interface {
	MediaReader
	// StageProfileImage 在 ctx 下写入 ownerID 的随机新文件；允许空文件进入原解码错误路径。
	StageProfileImage(ctx context.Context, ownerID, name, extension string, reader io.Reader) (domain.StagedMedia, error)
	// GenerateProfileImage 在 ctx 下把本请求 input 转换为 ownerID 的随机新输出，失败只回收尚未引用的输出。
	GenerateProfileImage(ctx context.Context, ownerID string, input domain.StagedMedia, options domain.ProfileImageOptions) (domain.StagedMedia, error)
}
