package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// SharedLinkStore 隔离原分享记录、资源范围和匿名身份；所有 ctx 取消须传播到数据库，不保存会话凭据日志。
type SharedLinkStore interface {
	// SharedLink 按 userID/id 查找可见原记录并按 mode 加载，找不到返回 ErrNotFound。
	SharedLink(ctx context.Context, userID, id string, mode domain.SharedProjection) (domain.SharedLinkView, error)
	// SharedLinks 查询 userID，id/album 可选，按原创建时间倒序返回列表封面。
	SharedLinks(ctx context.Context, userID string, id, album *string) ([]domain.SharedLinkView, error)
	// CreateSharedLink 保存 input 后插入资产关联，保留原非事务阶段失败行为。
	CreateSharedLink(ctx context.Context, input domain.SharedLinkCreate) (domain.SharedLinkView, error)
	// PatchSharedLink 写 id 的 patch 并可追加 assets；空追加不写关联，保留原普通插入冲突。
	PatchSharedLink(ctx context.Context, userID, id string, patch domain.SharedLinkPatch, assets []string) (domain.SharedLinkView, error)
	// DeleteSharedLink 删除 id，不删除资产/原片。
	DeleteSharedLink(ctx context.Context, id string) error
	// DeleteSharedAssets 移除 id 中 assets，返回实际删除 ID；重复请求项不改变返回集合。
	DeleteSharedAssets(ctx context.Context, id string, assets []string) ([]string, error)
	// SharedIdentity 按 key 或 slug 查原有效关联及用户，expiry 由应用校验，album 已删除不返回。
	SharedIdentity(ctx context.Context, key []byte, slug *string) (domain.SharedLink, domain.User, error)
	// SharedAssetAccess 返回 linkID 可读取的 ids，包括分享照片的 motion 引用，不以 owner 身份放行。
	SharedAssetAccess(ctx context.Context, linkID string, ids []string) ([]string, error)
	// SharedAlbumAccess 在 ctx 下重新读取 linkID 的 album 关联，保留精确 UUID 比较和请求内撤销检查。
	SharedAlbumAccess(ctx context.Context, linkID, albumID string) (bool, error)
	// ShareableAssets 返回 userID 的 asset.share 子集；PIN 不扩展本人 locked 资源。
	ShareableAssets(ctx context.Context, userID string, ids []string) ([]string, error)
	// CanShareAlbum 检查 userID 是否为 album 的 owner/editor。
	CanShareAlbum(ctx context.Context, userID, album string) (bool, error)
}
