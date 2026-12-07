package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Activities 使用原相簿访问规则实现评论/点赞；不扩展分享链接或管理员权限。
type Activities struct {
	store  ports.ActivityStore
	albums *Albums
}

// NewActivities 绑定 store 与 albums；资源检查和数据库写入保持源顺序。
func NewActivities(store ports.ActivityStore, albums *Albums) *Activities {
	return &Activities{store: store, albums: albums}
}

// List 在 ctx 下验证 actor 相簿可读后查询 query；只相簿级筛选忽略同时给定的资产。
func (s *Activities) List(ctx context.Context, actor domain.Actor, query domain.ActivityQuery) ([]domain.Activity, error) {
	if _, e := s.albums.albumAccess(ctx, actor, query.AlbumID, "album.read"); e != nil {
		return nil, e
	}
	if query.AlbumOnly {
		query.AssetID = nil
	}
	return s.store.Activities(ctx, query)
}

// Statistics 在 ctx 下验证 actor 可读 albumID，再按可选 assetID 返回原过滤计数。
func (s *Activities) Statistics(ctx context.Context, actor domain.Actor, albumID string, assetID *string) (domain.ActivityStatistics, error) {
	if _, e := s.albums.albumAccess(ctx, actor, albumID, "album.read"); e != nil {
		return domain.ActivityStatistics{}, e
	}
	return s.store.ActivityStatistics(ctx, albumID, assetID)
}

// Create 在 ctx 下保存 actor 的 input；重复点赞返回旧对象及 duplicate=true，评论从不去重。
func (s *Activities) Create(ctx context.Context, actor domain.Actor, input domain.ActivityCreate) (domain.Activity, bool, error) {
	allowed, e := s.store.CanCreateActivity(ctx, input.AlbumID, actor.User.ID)
	if e != nil {
		return domain.Activity{}, false, e
	}
	if actor.SharedLink != nil || !allowed {
		return domain.Activity{}, false, fault(domain.Invalid, "Not found or no activity.create access")
	}
	if input.Liked {
		liked := true
		uid := actor.User.ID
		query := domain.ActivityQuery{AlbumID: input.AlbumID, AssetID: input.AssetID, UserID: &uid, AlbumOnly: input.AssetID == nil, Liked: &liked}
		rows, e := s.store.Activities(ctx, query)
		if e != nil {
			return domain.Activity{}, false, e
		}
		if len(rows) > 0 {
			return rows[0], true, nil
		}
		input.Comment = nil
	}
	value, e := s.store.CreateActivity(ctx, actor.User.ID, input)
	return value, false, e
}

// Delete 在 ctx 下检查 actor 是 id 的作者或相簿 owner 后删除；重复删除仍返回原访问失败。
func (s *Activities) Delete(ctx context.Context, actor domain.Actor, id string) error {
	allowed, e := s.store.CanDeleteActivity(ctx, id, actor.User.ID)
	if e != nil {
		return e
	}
	if actor.SharedLink != nil || !allowed {
		return fault(domain.Invalid, "Not found or no activity.delete access")
	}
	return s.store.DeleteActivity(ctx, id)
}
