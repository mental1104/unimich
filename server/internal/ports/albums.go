package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// AlbumEvents 发送原共享相簿刷新事件，成员列表必须由应用层在写入前取得。
type AlbumEvents interface {
	// AlbumChanged 在 ctx 下只向 userIDs 房间发送 albumID，不携带相簿内容。
	AlbumChanged(ctx context.Context, albumID string, userIDs []string) error
}

// AlbumNotificationJobs 将邀请和新增媒体通知交给原worker，不在API中发送邮件或伪造本地通知。
type AlbumNotificationJobs interface {
	// InviteAlbum 在 ctx 下投递 albumID/recipientID/senderName 对应的原 NotifyAlbumInvite。
	InviteAlbum(ctx context.Context, albumID, recipientID, senderName string) error
	// ScheduleAlbumUpdate 在 ctx 下先移除同 albumID/recipientID 的旧任务，再按原五分钟延迟重新投递。
	ScheduleAlbumUpdate(ctx context.Context, albumID, recipientID string) error
}

// AlbumStore 定义相册用例需要的持久化能力；所有 ctx 取消向数据库传播，不向上暴露 sqlc 模型。
type AlbumStore interface {
	// AlbumViews 按授权范围批量读取相册、成员和统计，沿用列表顺序。
	AlbumViews(ctx context.Context, userID string, query domain.AlbumQuery) ([]domain.AlbumView, error)
	// ActiveAlbumUsers 返回 ids 中仍有效的账号，供普通相册创建与分享验证，不授予管理读取权限。
	ActiveAlbumUsers(ctx context.Context, ids []string) ([]string, error)
	// AlbumDefaultOrder 返回 userID 的实际相册排序偏好，无覆盖值时使用 desc。
	AlbumDefaultOrder(ctx context.Context, userID string) (string, error)
	// AlbumRole 读取 userID 在有效 albumID 的真实角色，缺失返回 ErrNotFound。
	AlbumRole(ctx context.Context, albumID, userID string) (string, error)
	// AlbumView 读取 id 的相册，actorID 控制成员排序，tags/contributors 决定是否加载可选数据。
	AlbumView(ctx context.Context, id, actorID string, tags, contributors bool) (domain.AlbumView, error)
	// Albums 返回 userID 可见且符合 query 的有效相册，空列表为非 nil。
	Albums(ctx context.Context, userID string, query domain.AlbumQuery) ([]domain.Album, error)
	// CreateAlbum 在同一事务保存 input 的相册、成员和初始资产，返回新 ID。
	CreateAlbum(ctx context.Context, input domain.AlbumCreate) (string, error)
	// UpdateAlbum 原子应用 id 的 patch，nil 字段保持不变，标签列表为空时清空引用。
	UpdateAlbum(ctx context.Context, id string, patch domain.AlbumPatch) error
	// DeleteAlbum 删除精确 id 及其关系，不删除引用的资产。
	DeleteAlbum(ctx context.Context, id string) error
	// RepairAlbumThumbnails 按原规则修复无效封面，只写派生引用，不读取或修改原片。
	RepairAlbumThumbnails(ctx context.Context) error
	// ShareableAlbumAssets 返回 userID 对 ids 具有分享权限的集合，包含相册、伙伴和 Live Photo 访问。
	ShareableAlbumAssets(ctx context.Context, userID string, ids []string) ([]string, error)
	// AlbumAssetIDs 读取 albumID 中与 ids 相交的关系，空输入返回空列表。
	AlbumAssetIDs(ctx context.Context, albumID string, ids []string) ([]string, error)
	// AddAlbumAssets 加入 albumID 的 ids，重复关系不失败，并设置缺省封面及更新时间。
	AddAlbumAssets(ctx context.Context, albumID string, ids []string) error
	// RemoveAlbumAssets 只删除 albumID 的 ids 引用，不删除资产。
	RemoveAlbumAssets(ctx context.Context, albumID string, ids []string) error
	// OwnedAlbumTags 返回 userID 拥有的 ids，供应用验证标签引用范围。
	OwnedAlbumTags(ctx context.Context, userID string, ids []string) ([]string, error)
	// AddAlbumMember 将 member 加入 albumID，必须由应用事先检查用户与角色。
	AddAlbumMember(ctx context.Context, albumID string, member domain.AlbumMembership) error
	// UpdateAlbumMember 修改 albumID 中 userID 的 role，不存在时按原语义无操作。
	UpdateAlbumMember(ctx context.Context, albumID, userID, role string) error
	// DeleteAlbumMember 仅删除 albumID 中 userID 的成员关系。
	DeleteAlbumMember(ctx context.Context, albumID, userID string) error
	// AlbumMapMarkers 返回 albumID 中未删除且有完整坐标的实际资源标记，按拍摄日期倒序。
	AlbumMapMarkers(ctx context.Context, albumID string) ([]domain.MapMarker, error)
}

// SharedIndexStore 仅查当前账号仍有成员资格的相簿资产。
type SharedIndexStore interface {
	SharedIndex(context.Context, string, []string) ([]domain.SharedIndexItem, error)
}
