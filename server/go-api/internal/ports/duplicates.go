package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// DuplicateStore 提供用户限定的分组读取和解除关联；ctx 取消传播，不删除媒体文件。
type DuplicateStore interface {
	// DuplicateGroup 只读取 userID/id 的可见非堆叠成员，不执行 singleton 清理；允许单成员组。
	DuplicateGroup(ctx context.Context, userID, id string) (domain.DuplicateGroup, error)
	// MergeDuplicateAlbums 将 keeper 加入 userID 可编辑且关联 members 的有效相簿，不修改封面/日期。
	MergeDuplicateAlbums(ctx context.Context, userID, keeper string, members []string) error
	// ReplaceDuplicateTags 以 userID 拥有的 ids 替换 keeper 标签；有合法标签时写全部 values 和原 tags 锁。
	ReplaceDuplicateTags(ctx context.Context, userID, keeper string, ids, values []string) error
	// MutableAssetIDs 查询原删除权限，elevated 决定本人 locked 访问。
	MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error)
	// PatchAssetFields 为 userID/ids 写 patch；调用方已完成权限检查。
	PatchAssetFields(ctx context.Context, userID string, ids []string, patch domain.AssetFieldsPatch) (int64, error)
	// PatchEXIF 为 userID/ids 写原元数据锁；single=false 保留原 update-only 行为。
	PatchEXIF(ctx context.Context, userID string, ids []string, patch domain.EXIFPatch, single bool) error
	// TrashDuplicateAssets 对 userID/ids 一次设置删除时间/状态并清除 duplicateId，不直接删除文件。
	TrashDuplicateAssets(ctx context.Context, userID string, ids []string, force bool) error
	// DuplicateGroups 清理 userID 的单成员组后读取可见多成员组；修复跨用户 UUID 清理影响。
	DuplicateGroups(ctx context.Context, userID string) ([]domain.DuplicateGroup, error)
	// OwnedDuplicateIDs 返回 userID 对 ids 的原分组所有权，不排除 hidden/locked/stacked。
	OwnedDuplicateIDs(ctx context.Context, userID string, ids []string) ([]string, error)
	// DismissDuplicateGroups 清空 userID 对 ids 的分组关联，保留资产与文件。
	DismissDuplicateGroups(ctx context.Context, userID string, ids []string) error
}

// DuplicateEvents 只投递原 AssetTrashAll 的用户通知；永久删除通知由原 worker 终态产生。
type DuplicateEvents interface {
	// AssetsTrashed 在 ctx 下向 userID 房间发送原 ids 数组，不对其他用户广播。
	AssetsTrashed(ctx context.Context, userID string, ids []string) error
}
