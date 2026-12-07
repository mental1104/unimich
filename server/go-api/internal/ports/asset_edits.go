package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetEditStore 操作原非破坏性编辑表；ctx 控制数据库取消，不处理文件生成。
type AssetEditStore interface {
	// AssetEditState 返回 id 原 EXIF/类型信息，内连接不存在返回 ErrNotFound。
	AssetEditState(ctx context.Context, id string) (domain.AssetEditState, error)
	// AssetEdits 按原 sequence 顺序返回 id 编辑，无编辑时返回空列表。
	AssetEdits(ctx context.Context, id string) ([]domain.AssetEdit, error)
	// ReplaceAssetEdits 在一个事务中替换 id 的 edits，返回真实新生成 ID；空列表删除全部。
	ReplaceAssetEdits(ctx context.Context, id string, edits []domain.AssetEdit) ([]domain.AssetEdit, error)
}

// AssetEditJobs 只生产编辑派生图作业，不能用任务入队宣称图片已生成。
type AssetEditJobs interface {
	// GenerateEditedThumbnails 在 ctx 下为 id 生产原 AssetEditThumbnailGeneration 作业，无人为去重键。
	GenerateEditedThumbnails(ctx context.Context, id string) error
}
