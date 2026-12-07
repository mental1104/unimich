package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetUpdateStore 将原资产/EXIF 写入阶段与应用分离；不直接写原片、旁车或自行重建元数据。
type AssetUpdateStore interface {
	// UpdatedAssetRecord 在 ctx 下读取已验证写入 id 的裸资产，withEXIF 只在原单项更新时加载 EXIF，不带 owner/人物/堆叠关系。
	UpdatedAssetRecord(ctx context.Context, id string, withEXIF bool) (domain.AssetDetail, error)
	// MutableAssetIDs 在 ctx 下验证 userID 的 ids，elevated 只放开其本人锁定资产。
	MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error)
	// MutationState 在 ctx 下读取 id 的关联前状态，缺失返回 ErrNotFound。
	MutationState(ctx context.Context, id string) (domain.AssetMutationState, error)
	// PatchAssetFields 在 ctx 下仅对 userID 的 ids 应用 patch，返回实际影响数；无字段时不触发更新。
	PatchAssetFields(ctx context.Context, userID string, ids []string, patch domain.AssetFieldsPatch) (int64, error)
	// PatchEXIF 在 ctx 下对 userID 的 ids 写 patch，single 决定单项 upsert 或原批量只更新既有 EXIF。
	PatchEXIF(ctx context.Context, userID string, ids []string, patch domain.EXIFPatch, single bool) error
	// ShiftEXIF 在 ctx 下为 userID 的 ids 按 delta 分钟偏移日期，可选 zone 写入原时区文本。
	ShiftEXIF(ctx context.Context, userID string, ids []string, delta int64, zone *string) error
	// RemoveAssetAlbums 在 ctx 下移除 userID 拥有的 ids 的全部相簿关系，不删除资产。
	RemoveAssetAlbums(ctx context.Context, userID string, ids []string) error
}

// SidecarJobs 通过原 worker 写旁车，不能用成功 HTTP 或清空编辑锁替代实际文件处理。
type SidecarJobs interface {
	// WriteSidecar 在 ctx 下安排 id 的 SidecarWrite，返回真实队列任务 ID。
	WriteSidecar(ctx context.Context, id string) (string, error)
}

// AssetShowJobs 承接原 AssetShow 的缩略图任务；显示通知须由原 worker 成功处理后广播。
type AssetShowJobs interface {
	// ShowAsset 在 ctx 下为 id 投递原 AssetGenerateThumbnails，保留 notify=true；返回排队错误，不伪造完成。
	ShowAsset(ctx context.Context, id string) error
}
