package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// Albums 实现相册业务；路由负责 API Key scope，内部访问检查只计算资源权限。
type Albums struct {
	store         ports.AlbumStore
	shares        ports.SharedLinkStore
	events        ports.AlbumEvents
	notifications ports.AlbumNotificationJobs
}

// NewAlbums 为 store/shares/events/notifications 构造用例；只借用端口，不拥有连接或执行迁移。
func NewAlbums(store ports.AlbumStore, shares ports.SharedLinkStore, events ports.AlbumEvents, notifications ports.AlbumNotificationJobs) *Albums {
	return &Albums{store: store, shares: shares, events: events, notifications: notifications}
}

// albumAccess 在 ctx 下检查 actor 对 id 的 permission；不把管理员视为所有相册的所有者。
func (s *Albums) albumAccess(ctx context.Context, actor domain.Actor, id, permission string) (string, error) {
	if actor.SharedLink != nil {
		allowed, e := s.shares.SharedAlbumAccess(ctx, actor.SharedLink.ID, id)
		if e != nil {
			return "", e
		}
		if permission == "album.read" && allowed {
			return "shared", nil
		}
		return "", fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	role, e := s.store.AlbumRole(ctx, id, actor.User.ID)
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return "", e
	}
	allowed := e == nil && (role == "owner" || ((permission != "album.delete") && (role == "editor" || permission == "album.read")))
	if !allowed {
		return "", fault(domain.Invalid, "Not found or no "+permission+" access")
	}
	return role, nil
}

// albumView 在 ctx 下为 actor 加载 id，tags/contributors 决定可选字段，不存在时返回原业务错误。
func (s *Albums) albumView(ctx context.Context, id, actorID string, tags, contributors bool) (domain.AlbumView, error) {
	view, e := s.store.AlbumView(ctx, id, actorID, tags, contributors)
	if errors.Is(e, ports.ErrNotFound) {
		return view, fault(domain.Invalid, "Album not found")
	}
	return view, e
}

// stringSet 为 values 建立局部集合，只用于去重和逐项权限判定。
func stringSet(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

// Create 在 ctx 下为 actor 创建 input；过滤未授权资产，保留用户排序偏好与唯一创建者 owner。
func (s *Albums) Create(ctx context.Context, actor domain.Actor, input domain.AlbumCreate) (domain.AlbumView, error) {
	members := []domain.AlbumMembership{{UserID: actor.User.ID, Role: "owner"}}
	for _, m := range input.Members {
		if m.UserID == actor.User.ID {
			continue
		}
		users, e := s.store.ActiveAlbumUsers(ctx, []string{m.UserID})
		if e != nil {
			return domain.AlbumView{}, e
		}
		if len(users) == 0 {
			return domain.AlbumView{}, fault(domain.Invalid, "Invalid user")
		}
		members = append(members, m)
	}
	input.Members = members
	var e error
	input.AssetIDs, e = s.store.ShareableAlbumAssets(ctx, actor.User.ID, input.AssetIDs)
	if e != nil {
		return domain.AlbumView{}, e
	}
	input.Order, e = s.store.AlbumDefaultOrder(ctx, actor.User.ID)
	if e != nil {
		return domain.AlbumView{}, e
	}
	id, e := s.store.CreateAlbum(ctx, input)
	if e != nil {
		return domain.AlbumView{}, e
	}
	for _, member := range input.Members {
		if member.UserID != actor.User.ID {
			if e = s.notifications.InviteAlbum(ctx, id, member.UserID, actor.User.Name); e != nil {
				return domain.AlbumView{}, e
			}
		}
	}
	return s.albumView(ctx, id, actor.User.ID, false, false)
}

// List 在 ctx 下列出 actor 可见且符合 query 的相册，先修复失效封面引用。
func (s *Albums) List(ctx context.Context, actor domain.Actor, query domain.AlbumQuery) ([]domain.AlbumView, error) {
	if e := s.store.RepairAlbumThumbnails(ctx); e != nil {
		return nil, e
	}
	return s.store.AlbumViews(ctx, actor.User.ID, query)
}

// Get 在 ctx 下检查 actor 对 id 的读取权限，返回实际聚合、标签及共享贡献者。
func (s *Albums) Get(ctx context.Context, actor domain.Actor, id string) (domain.AlbumView, error) {
	if _, e := s.albumAccess(ctx, actor, id, "album.read"); e != nil {
		return domain.AlbumView{}, e
	}
	if e := s.store.RepairAlbumThumbnails(ctx); e != nil {
		return domain.AlbumView{}, e
	}
	return s.albumView(ctx, id, actor.User.ID, actor.SharedLink == nil, actor.SharedLink == nil)
}

// Update 在 ctx 下为 actor 更新 id 的 patch，封面必须来自本相册，标签必须属于当前用户。
func (s *Albums) Update(ctx context.Context, actor domain.Actor, id string, patch domain.AlbumPatch) (domain.AlbumView, error) {
	if _, e := s.albumAccess(ctx, actor, id, "album.update"); e != nil {
		return domain.AlbumView{}, e
	}
	if patch.ThumbnailID != nil {
		ids, e := s.store.AlbumAssetIDs(ctx, id, []string{*patch.ThumbnailID})
		if e != nil {
			return domain.AlbumView{}, e
		}
		if len(ids) == 0 {
			return domain.AlbumView{}, fault(domain.Invalid, "Invalid album thumbnail")
		}
	}
	if patch.TagIDs != nil {
		ids, e := s.store.OwnedAlbumTags(ctx, actor.User.ID, patch.TagIDs)
		if e != nil {
			return domain.AlbumView{}, e
		}
		if len(ids) != len(stringSet(patch.TagIDs)) {
			return domain.AlbumView{}, fault(domain.Invalid, "Invalid album tag")
		}
	}
	if e := s.store.UpdateAlbum(ctx, id, patch); e != nil {
		return domain.AlbumView{}, e
	}
	return s.albumView(ctx, id, actor.User.ID, true, false)
}

// Delete 在 ctx 下仅允许 actor 所拥有的 id 删除，不删除原片或资产记录。
func (s *Albums) Delete(ctx context.Context, actor domain.Actor, id string) error {
	if _, e := s.albumAccess(ctx, actor, id, "album.delete"); e != nil {
		return e
	}
	return s.store.DeleteAlbum(ctx, id)
}

// Statistics 在 ctx 下按原有 owned/shared/notShared 三个查询统计 actor 可见相册。
func (s *Albums) Statistics(ctx context.Context, actor domain.Actor) (domain.AlbumStatistics, error) {
	yes, no := true, false
	owned, e := s.store.Albums(ctx, actor.User.ID, domain.AlbumQuery{Owned: &yes})
	if e != nil {
		return domain.AlbumStatistics{}, e
	}
	shared, e := s.store.Albums(ctx, actor.User.ID, domain.AlbumQuery{Shared: &yes})
	if e != nil {
		return domain.AlbumStatistics{}, e
	}
	private, e := s.store.Albums(ctx, actor.User.ID, domain.AlbumQuery{Owned: &yes, Shared: &no})
	return domain.AlbumStatistics{Owned: int64(len(owned)), Shared: int64(len(shared)), NotShared: int64(len(private))}, e
}

// Assets 在 ctx 下为 actor 增删 id 的 ids 引用；remove 决定操作，逐项结果保留输入顺序。
func (s *Albums) Assets(ctx context.Context, actor domain.Actor, id string, ids []string, remove bool) ([]domain.BulkIDResult, error) {
	var view domain.AlbumView
	var e error
	permission := "albumAsset.create"
	if remove {
		permission = "albumAsset.delete"
	}
	if !remove {
		if view, e = s.albumView(ctx, id, actor.User.ID, false, false); e != nil {
			return nil, e
		}
	}
	role, e := s.albumAccess(ctx, actor, id, permission)
	if e != nil {
		return nil, e
	}
	if remove {
		view, e = s.albumView(ctx, id, actor.User.ID, false, false)
		if e != nil {
			return nil, e
		}
	}
	existing, e := s.store.AlbumAssetIDs(ctx, id, ids)
	if e != nil {
		return nil, e
	}
	allowed, e := s.store.ShareableAlbumAssets(ctx, actor.User.ID, ids)
	if e != nil {
		return nil, e
	}
	present, canShare := stringSet(existing), stringSet(allowed)
	results := make([]domain.BulkIDResult, 0, len(ids))
	changes := []string{}
	for _, assetID := range ids {
		result := domain.BulkIDResult{ID: assetID}
		if remove {
			if !present[assetID] {
				result.Error = "not_found"
			} else if role != "owner" && !canShare[assetID] {
				result.Error = "no_permission"
			} else {
				result.Success = true
				delete(present, assetID)
				changes = append(changes, assetID)
			}
		} else {
			if present[assetID] {
				result.Error = "duplicate"
			} else if !canShare[assetID] {
				result.Error = "no_permission"
			} else {
				result.Success = true
				present[assetID] = true
				changes = append(changes, assetID)
			}
		}
		results = append(results, result)
	}
	if len(changes) > 0 {
		if remove {
			e = s.store.RemoveAlbumAssets(ctx, id, changes)
			if e == nil {
				e = s.store.RepairAlbumThumbnails(ctx)
			}
		} else {
			e = s.store.AddAlbumAssets(ctx, id, changes)
		}
		if e == nil {
			e = s.notifyAlbumChange(ctx, actor.User.ID, view, !remove)
		}
	}
	return results, e
}

// AddToAlbums 在 ctx 下将 actor 可分享的 assetIDs 加入可编辑的 albumIDs，返回是否产生新关系。
func (s *Albums) AddToAlbums(ctx context.Context, actor domain.Actor, albumIDs, assetIDs []string) (bool, string, error) {
	allowedAlbums := []string{}
	for _, id := range albumIDs {
		role, e := s.store.AlbumRole(ctx, id, actor.User.ID)
		if e != nil && !errors.Is(e, ports.ErrNotFound) {
			return false, "", e
		}
		if role == "owner" || role == "editor" {
			allowedAlbums = append(allowedAlbums, id)
		}
	}
	if len(allowedAlbums) == 0 {
		return false, "no_permission", nil
	}
	assets, e := s.store.ShareableAlbumAssets(ctx, actor.User.ID, assetIDs)
	if e != nil {
		return false, "", e
	}
	if len(assets) == 0 {
		return false, "no_permission", nil
	}
	success := false
	changed := []domain.AlbumView{}
	for _, id := range allowedAlbums {
		existing, e := s.store.AlbumAssetIDs(ctx, id, assets)
		if e != nil {
			return false, "", e
		}
		present := stringSet(existing)
		newIDs := []string{}
		for _, assetID := range assets {
			if !present[assetID] {
				newIDs = append(newIDs, assetID)
			}
		}
		if len(newIDs) > 0 {
			view, viewError := s.albumView(ctx, id, actor.User.ID, false, false)
			if viewError != nil {
				return false, "", viewError
			}
			if e = s.store.AddAlbumAssets(ctx, id, newIDs); e != nil {
				return false, "", e
			}
			success = true
			changed = append(changed, view)
		}
	}
	if success {
		// 与原批量入口一样，待各相簿写入阶段完成后才投递事件；中途错误不发已收集的通知。
		for _, view := range changed {
			if e = s.notifyAlbumChange(ctx, actor.User.ID, view, true); e != nil {
				return false, "", e
			}
		}
		return true, "", nil
	}
	return false, "duplicate", nil
}

// AddUsers 在 ctx 下允许 actor 的 owner/editor 分享 id；已有成员不改角色，禁止新增 owner。
func (s *Albums) AddUsers(ctx context.Context, actor domain.Actor, id string, members []domain.AlbumMembership) (domain.AlbumView, error) {
	if _, e := s.albumAccess(ctx, actor, id, "album.share"); e != nil {
		return domain.AlbumView{}, e
	}
	view, e := s.albumView(ctx, id, actor.User.ID, false, false)
	if e != nil {
		return view, e
	}
	existing := map[string]bool{}
	for _, m := range view.Members {
		existing[m.User.ID] = true
	}
	for _, m := range members {
		if m.Role == "owner" {
			return view, fault(domain.Invalid, "Cannot add another owner")
		}
		if existing[m.UserID] {
			continue
		}
		users, e := s.store.ActiveAlbumUsers(ctx, []string{m.UserID})
		if e != nil {
			return view, e
		}
		if len(users) == 0 {
			return view, fault(domain.Invalid, "Invalid user")
		}
		if e = s.store.AddAlbumMember(ctx, id, m); e != nil {
			return view, e
		}
		if e = s.notifications.InviteAlbum(ctx, id, m.UserID, actor.User.Name); e != nil {
			return view, e
		}
	}
	return s.albumView(ctx, id, actor.User.ID, false, false)
}

// notifyAlbumChange 在 ctx 下通知 view 的原成员；addition 为真才为非 actorID 成员重置延迟通知。
// 删除媒体只刷新，不取消或重置原来的新增通知；移除成员也不在此伪造新的订阅规则。
func (s *Albums) notifyAlbumChange(ctx context.Context, actorID string, view domain.AlbumView, addition bool) error {
	users := make([]string, 0, len(view.Members))
	for _, member := range view.Members {
		users = append(users, member.User.ID)
	}
	if e := s.events.AlbumChanged(ctx, view.Album.ID, users); e != nil {
		return e
	}
	if addition {
		for _, user := range users {
			if user != actorID {
				if e := s.notifications.ScheduleAlbumUpdate(ctx, view.Album.ID, user); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// RemoveUser 在 ctx 下从 id 移除 userID；actor 可以自行退出，最后一个 owner 始终保留。
func (s *Albums) RemoveUser(ctx context.Context, actor domain.Actor, id, userID string) error {
	if userID == "me" {
		userID = actor.User.ID
	}
	view, e := s.albumView(ctx, id, actor.User.ID, false, false)
	if e != nil {
		return e
	}
	role := ""
	owners := 0
	for _, m := range view.Members {
		if m.Role == "owner" {
			owners++
		}
		if m.User.ID == userID {
			role = m.Role
		}
	}
	if role == "" {
		return fault(domain.Invalid, "Album not shared with user")
	}
	if role == "owner" && owners == 1 {
		return fault(domain.Invalid, "Cannot remove the last album owner")
	}
	if actor.User.ID != userID {
		if _, e = s.albumAccess(ctx, actor, id, "album.share"); e != nil {
			return e
		}
	}
	return s.store.DeleteAlbumMember(ctx, id, userID)
}

// UpdateUser 在 ctx 下由 actor 修改 id 中 userID 的 role；原始 owner 不允许被直接降权。
func (s *Albums) UpdateUser(ctx context.Context, actor domain.Actor, id, userID, role string) error {
	if _, e := s.albumAccess(ctx, actor, id, "album.share"); e != nil {
		return e
	}
	view, e := s.albumView(ctx, id, userID, false, false)
	if e != nil {
		return e
	}
	if len(view.Members) > 0 && view.Members[0].User.ID == userID {
		return fault(domain.Invalid, "User is owner")
	}
	return s.store.UpdateAlbumMember(ctx, id, userID, role)
}

// MapMarkers 在 ctx 下验证 actor 对 id 的权限并读取数据库中实际的坐标。
func (s *Albums) MapMarkers(ctx context.Context, actor domain.Actor, id string) ([]domain.MapMarker, error) {
	if _, e := s.albumAccess(ctx, actor, id, "album.read"); e != nil {
		return nil, e
	}
	if actor.SharedLink != nil && !actor.SharedLink.ShowMetadata {
		return []domain.MapMarker{}, nil
	}
	return s.store.AlbumMapMarkers(ctx, id)
}

// SharedIndex 不接受公开链接、API key 或调用方指定的接收账号。
func (s *Albums) SharedIndex(ctx context.Context, actor domain.Actor, ids []string) ([]domain.SharedIndexItem, error) {
	store, ok := s.store.(ports.SharedIndexStore)
	if !ok || actor.Session == nil || actor.Key != nil || actor.SharedLink != nil {
		return nil, fault(domain.Forbidden, "Login session required")
	}
	if len(ids) == 0 || len(ids) > 2000 {
		return nil, fault(domain.Invalid, "Invalid shared index batch")
	}
	return store.SharedIndex(ctx, actor.User.ID, ids)
}
