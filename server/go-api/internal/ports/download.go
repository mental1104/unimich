package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
)

// DownloadStore 定义下载规划查询，所有 ctx 向数据库传播，调用者在查询前执行资源权限校验。
type DownloadStore interface {
	// DownloadAssets 返回 selection 对应的未删除且有 EXIF 的资产，保留原数据库流的排序语义。
	DownloadAssets(ctx context.Context, selection domain.DownloadSelection) ([]domain.DownloadAsset, error)
	// DownloadMotion 返回 ids 的未删除且有 EXIF 的运动资源，包含路径用于嵌入视频偏好判断。
	DownloadMotion(ctx context.Context, ids []string) ([]domain.DownloadAsset, error)
	// IncludeEmbeddedVideos 返回 userID 的实际下载偏好，缺省为 false。
	IncludeEmbeddedVideos(ctx context.Context, userID string) (bool, error)
	// CanDownloadAlbum 返回 userID 是否为有效 albumID 的 owner/editor/viewer，不扩展管理员权限。
	CanDownloadAlbum(ctx context.Context, userID, albumID string) (bool, error)
}

// ArchiveFiles 提供 ZIP 流，不向 HTTP 暴露磁盘访问或引入 TypeScript 打包进程。
type ArchiveFiles interface {
	// Archive 在 ctx 下流式打包 entries，返回由调用方关闭的只读流；缺失文件按原归档库语义跳过。
	Archive(ctx context.Context, entries []domain.ArchiveEntry) (io.ReadCloser, error)
}
