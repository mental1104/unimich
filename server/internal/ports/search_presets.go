package ports

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
)

// ErrSearchPresetConflict 仅表示原目录/规则的唯一名称冲突，不吞掉其他数据库错误。
var ErrSearchPresetConflict = errors.New("search preset name conflict")

// SearchPresetStore 按 userID 隔离规则和目录；所有 ctx 取消向数据库传播，不操作媒体。
type SearchPresetStore interface {
	// MoveSearchPresetFolder 按账号在事务中只更新目录顺序，不改规则归属。
	MoveSearchPresetFolder(ctx context.Context, userID, id string, beforeID *string) (bool, error)

	// SetSearchPresetCover 只允许自有规则和未删除的自有或仍可读的时间线伙伴照片，nil 恢复自动封面。
	SetSearchPresetCover(ctx context.Context, userID, id string, assetID *string) (bool, error)

	// SearchPresets 读取 userID 的规则，byPosition 决定目录位置排序而非旧名称排序。
	SearchPresets(ctx context.Context, userID string, byPosition bool) ([]domain.SearchPreset, error)
	// SearchPresetFolders 按个人顺序返回 userID 的一级目录。
	SearchPresetFolders(ctx context.Context, userID string) ([]domain.SearchPresetFolder, error)
	// SearchPresetFolderExists 检查 userID/id，不把外部目录视为可用目标。
	SearchPresetFolderExists(ctx context.Context, userID, id string) (bool, error)
	// CreateSearchPreset 保存 userID/input，重名返回 ErrSearchPresetConflict。
	CreateSearchPreset(ctx context.Context, userID string, input domain.SearchPresetInput) (domain.SearchPreset, error)
	// UpdateSearchPreset 更新 userID/id 的完整 input，缺失返回 ErrNotFound。
	UpdateSearchPreset(ctx context.Context, userID, id string, input domain.SearchPresetInput) (domain.SearchPreset, error)
	// DeleteSearchPreset 删除 userID/id，返回是否存在。
	DeleteSearchPreset(ctx context.Context, userID, id string) (bool, error)
	// SaveSearchPresetFolder 为 userID 创建/改名 name，id 空表示创建，缺失返回 ErrNotFound。
	SaveSearchPresetFolder(ctx context.Context, userID, id, name string) (domain.SearchPresetFolder, error)
	// DeleteSearchPresetFolder 删除 userID/id，通过原 FK 保留规则并置空归属。
	DeleteSearchPresetFolder(ctx context.Context, userID, id string) (bool, error)
	// MoveSearchPreset 为 userID/id 在事务内移动 position，仅重排目标组；失败不写入。
	MoveSearchPreset(ctx context.Context, userID, id string, position domain.SearchPresetPosition) (bool, error)
}

// SmartShareStore 仅允许为本人的智能相簿创建或刷新共享目录。
type SmartShareStore interface {
	SharePreset(context.Context, string, string) (string, error)
	ShareDelta(context.Context, string, string, string, string) (domain.ShareDelta, error)
}
