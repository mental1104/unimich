package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// Timeline 保留原时间轴检查顺序，不让伙伴/分享身份继承本人私有筛选能力。
type Timeline struct {
	store  ports.TimelineStore
	albums *Albums
	tags   *Tags
}

// NewTimeline 绑定 store/albums/tags，权限用例复用已有资源访问规则。
func NewTimeline(store ports.TimelineStore, albums *Albums, tags *Tags) *Timeline {
	return &Timeline{store: store, albums: albums, tags: tags}
}

// prepare 在 ctx 下检查 actor/query 并构造原 userIds；任何失败发生在媒体查询之前。
func (s *Timeline) prepare(ctx context.Context, actor domain.Actor, q domain.TimelineQuery) (domain.TimelineQuery, error) {
	if len(q.Ratings) > 0 && actor.SharedLink != nil {
		return q, fault(domain.Invalid, "Ratings require an authenticated user")
	}
	if len(q.AlbumRatings) > 0 && (q.AlbumID == "" || actor.SharedLink != nil) {
		return q, fault(domain.Invalid, "Album ratings require an album and an authenticated user")
	}
	if q.AlbumLike != "" && (q.AlbumID == "" || actor.SharedLink != nil) {
		return q, fault(domain.Invalid, "Album like filters require an album and an authenticated user")
	}
	if q.Visibility == "locked" && (actor.Session == nil || actor.Session.PINExpiresAt == nil || !actor.Session.PINExpiresAt.After(time.Now())) {
		return q, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	if q.AlbumID != "" {
		if _, e := s.albums.albumAccess(ctx, actor, q.AlbumID, "album.read"); e != nil {
			return q, e
		}
	} else if q.UserID == "" {
		q.UserID = actor.User.ID
	}
	if q.UserID != "" {
		ok := q.UserID == actor.User.ID
		if !ok {
			var e error
			ok, e = s.store.PartnerExists(ctx, q.UserID, actor.User.ID, false)
			if e != nil {
				return q, e
			}
		}
		if actor.SharedLink != nil || !ok {
			return q, fault(domain.Invalid, "Not found or no timeline.read access")
		}
	}
	if q.Partners || (q.UserID != "" && q.UserID != actor.User.ID) {
		if q.Visibility == "" {
			q.Visibility = "timeline"
		}
		if q.Visibility != "timeline" || q.Trashed || q.Favorite != nil {
			return q, fault(domain.Invalid, "Only non-archived, non-trashed, non-favorited, non-locked assets can be requested for other users")
		}
	}
	if q.TagID != "" {
		if actor.SharedLink != nil {
			return q, fault(domain.Invalid, "Not found or no tag.read access")
		}
		if e := s.tags.requireTag(ctx, actor, q.TagID, "tag.read"); e != nil {
			return q, e
		}
	}
	q.MetadataHidden = actor.SharedLink != nil && !actor.SharedLink.ShowMetadata
	// 主时间线按具体相簿成员关系补充他人资产，不能把相簿所有者加入 ScopeUsers 而暴露整库。
	// 收藏、回收站、归档、人物、标签和地图仍保留原有作用域。
	q.SharedAlbums = actor.SharedLink == nil && q.AlbumID == "" && q.UserID == actor.User.ID &&
		!q.Trashed && (q.Visibility == "" || q.Visibility == "timeline") && q.Favorite == nil &&
		q.PersonID == "" && q.TagID == "" && q.Box == nil
	if q.MetadataHidden {
		q.Coordinates = false
	}
	if q.UserID != "" {
		q.ScopeUsers = []string{q.UserID}
		if q.Partners {
			partners, e := s.store.Partners(ctx, actor.User.ID, false)
			if e != nil {
				return q, e
			}
			for _, p := range partners {
				if q.PersonID != "" || p.InTimeline {
					q.ScopeUsers = append(q.ScopeUsers, p.User.ID)
				}
			}
		}
	}
	return q, nil
}

// Buckets 在 ctx 下为 actor/query 返回原月计数，空结果为非 nil 列表。
func (s *Timeline) Buckets(ctx context.Context, actor domain.Actor, query domain.TimelineQuery) ([]domain.TimelineBucketCount, error) {
	q, e := s.prepare(ctx, actor, query)
	if e != nil {
		return nil, e
	}
	return s.store.TimelineBuckets(ctx, actor, q)
}

// Bucket 在 ctx 下为 actor/query 读取 bucket 的预序列化平行数组，保留原 SQL 日期错误。
func (s *Timeline) Bucket(ctx context.Context, actor domain.Actor, query domain.TimelineQuery, bucket string) ([]byte, error) {
	q, e := s.prepare(ctx, actor, query)
	if e != nil {
		return nil, e
	}
	return s.store.TimelineBucket(ctx, actor, q, bucket)
}
