package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetCopyStore 保留原分阶段提交行为，任一阶段错误不撤回已经提交的前序关系。
type AssetCopyStore interface {
	// MutableAssetIDs 在 ctx 下检查 userID 对 ids 的所有权，elevated 仅放开本人 locked 资产。
	MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error)
	// AssetCopyState 返回 id 的真实复制前状态，无行返回 ErrNotFound。
	AssetCopyState(ctx context.Context, id string) (domain.AssetCopyState, error)
	// CopyAssetAlbums 合并 sourceID 相册关系到 targetID，已有关联不重复插入。
	CopyAssetAlbums(ctx context.Context, sourceID, targetID string) error
	// CopyAssetShares 合并 sourceID 直接分享关系到 targetID，不代替相册分享语义。
	CopyAssetShares(ctx context.Context, sourceID, targetID string) error
	// MergeCopiedStack 移动 sourceID 堆叠全部成员到 targetID，之后调用方再删除原堆叠。
	MergeCopiedStack(ctx context.Context, sourceID, targetID string) error
	// DeleteCopiedStack 删除 id 堆叠，由原 FK 清空剩余引用，不删除资产或文件。
	DeleteCopiedStack(ctx context.Context, id string) error
	// AssignCopiedStack 将 assetID 加入 stackID，不创建新堆叠。
	AssignCopiedStack(ctx context.Context, assetID, stackID string) error
	// CopyAssetFavorite 仅设置 targetID 收藏状态，保留原触发器副作用。
	CopyAssetFavorite(ctx context.Context, targetID string, value bool) error
	// SaveCopiedSidecar 按原唯一键 upsert assetID/path，不清空其他文件或编辑状态。
	SaveCopiedSidecar(ctx context.Context, assetID, path string) error
}

// AssetCopyFiles 只接受应用已授权的数据库路径，不接收 HTTP 任意文件路径。
type AssetCopyFiles interface {
	// CopyAssetSidecar 在 ctx 下先删除 previousTarget，再将 source 复制到 targetOriginal.xmp；返回实际目标路径。
	CopyAssetSidecar(ctx context.Context, source, targetOriginal string, previousTarget *string) (string, error)
}

// AssetCopyJobs 只触发已授权目标的原强制 metadata，不重新使用其他资源权限改变复制语义。
type AssetCopyJobs interface {
	// RefreshCopiedMetadata 在 ctx 下以原 assetType 为 id 记账并投递 metadata force，失败按原阶段记录。
	RefreshCopiedMetadata(ctx context.Context, id, assetType string) error
}
