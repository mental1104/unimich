package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetFileStore 使用原文件表与所有权规则，所有查询和写入随 ctx 取消，不执行迁移或文件 I/O。
type AssetFileStore interface {
	// SearchAssetFiles 返回 query 筛选结果，保持数据库原顺序，空结果为非 nil 列表。
	SearchAssetFiles(ctx context.Context, query domain.AssetFileQuery) ([]domain.AssetFileRecord, error)
	// AssetFileByID 返回 id 的原记录，无行返回 ErrNotFound；调用方必须先验证资源权限。
	AssetFileByID(ctx context.Context, id string) (domain.AssetFileRecord, error)
	// OwnsAssetFile 根据 userID/id 检查文件所属资产，elevated 只放开本人 locked 可见性。
	OwnsAssetFile(ctx context.Context, userID, id string, elevated bool) (bool, error)
	// DeleteAssetFile 删除已授权 id 的元数据，重复删除不失败；文件删除交由原 worker。
	DeleteAssetFile(ctx context.Context, id string) error
}

// AssetFileJobs 仅生产原文件清理任务，队列连接归装配层所有。
type AssetFileJobs interface {
	// DeleteAssetFiles 在 ctx 下投递数据库已授权的 paths；不据入队结果宣称文件已删除。
	DeleteAssetFiles(ctx context.Context, paths []string) error
}
