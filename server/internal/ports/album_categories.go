package ports

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
)

// ErrAlbumCategoryConflict 仅表示原个人大组名称唯一冲突。
var ErrAlbumCategoryConflict = errors.New("album category name conflict")

// AlbumCategoryStore 操作个人目录表；ctx 取消向数据库传播，不修改相簿内容或成员。
type AlbumCategoryStore interface {
	// AlbumCategoryState 读取 userID 的大组及仍有可见相簿的映射，原读取非事务快照。
	AlbumCategoryState(ctx context.Context, userID string) (domain.AlbumCategoryState, error)
	// SaveAlbumCategory 为 userID 创建/改名 id/name；id 空表示创建，缺失返回 ErrNotFound。
	SaveAlbumCategory(ctx context.Context, userID, id, name string) (domain.AlbumCategory, error)
	// DeleteAlbumCategory 删除 userID/id，通过原 FK 移除个人映射而保留相簿。
	DeleteAlbumCategory(ctx context.Context, userID, id string) (bool, error)
	SetTimelineExclusion(ctx context.Context, userID, key string, enabled bool) (bool, error)
	// SetAlbumHeading 原子更新具体分组内可见相簿的个人标题，空标题表示清除。
	SetAlbumHeading(ctx context.Context, userID, group string, keys []string, heading string) (bool, error)
	// SetAlbumHeadingOrder 只调整本人当前分组内已有标题的相对位置。
	SetAlbumHeadingOrder(ctx context.Context, userID, group string, headings []string) (bool, error)
	// AssignAlbumCategory 在事务内检查 userID 对 groupName 可见，并锁自有 categoryID；nil 恢复默认。
	AssignAlbumCategory(ctx context.Context, userID, groupName string, categoryID *string, displayName *string) (bool, error)
}
