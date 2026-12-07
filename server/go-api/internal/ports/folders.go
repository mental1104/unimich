package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FolderStore 只读取数据库中的原路径和裸资产，不遍历实际文件系统。
type FolderStore interface {
	// OriginalFolderPaths 在 ctx 下列出 userID 的去重父目录，保持数据库排序；路径异常返回错误。
	OriginalFolderPaths(ctx context.Context, userID string) ([]string, error)
	// OriginalFolderAssets 在 ctx 下按已转义 prefix 查询 userID 的直接子资源，附原 EXIF，不加载 owner/标签/堆叠。
	OriginalFolderAssets(ctx context.Context, userID, prefix string) ([]domain.AssetDetail, error)
}
