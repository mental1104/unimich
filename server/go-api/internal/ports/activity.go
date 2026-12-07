package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ActivityStore 负责原活动表操作；所有 ctx 取消向数据库传播，不执行媒体文件操作。
type ActivityStore interface {
	// Activities 按 query 查可显示反应，返回按创建时间升序的非 nil 列表。
	Activities(ctx context.Context, query domain.ActivityQuery) ([]domain.Activity, error)
	// CanCreateActivity 检查 userID 在 albumID 的有效成员关系和活动开关。
	CanCreateActivity(ctx context.Context, albumID, userID string) (bool, error)
	// CanDeleteActivity 检查 userID 是否为 id 作者或有效相簿 owner。
	CanDeleteActivity(ctx context.Context, id, userID string) (bool, error)
	// CreateActivity 保存 userID 的 input 并加载公开用户，不吞掉原数据库约束失败。
	CreateActivity(ctx context.Context, userID string, input domain.ActivityCreate) (domain.Activity, error)
	// DeleteActivity 删除精确 id；权限由应用事先确认。
	DeleteActivity(ctx context.Context, id string) error
	// ActivityStatistics 统计 albumID，可选 assetID 限定单资产。
	ActivityStatistics(ctx context.Context, albumID string, assetID *string) (domain.ActivityStatistics, error)
}
