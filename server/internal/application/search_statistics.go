package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"time"
)

// LegacyStatistics 在 ctx 下为 actor 统计旧条件；原统计不做目录文字分流，相册只作为本人/伙伴宇宙内的过滤条件，不改为相册授权扩张。
func (s *Search) LegacyStatistics(ctx context.Context, actor domain.Actor, q domain.MetadataSearch) (int64, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	if q.Visibility == "locked" && !elevated {
		return 0, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	return s.store.SearchLegacyCount(ctx, actor.User.ID, elevated, q)
}

// StructuredStatistics 在 ctx 下只应用原 scope/锁定策略；描述文字仍是资产谓词，不改写为相册搜索。
func (s *Search) StructuredStatistics(ctx context.Context, actor domain.Actor, q domain.StructuredSearch) (int64, error) {
	q, e := s.structuredScope(ctx, actor, q)
	if e != nil {
		return 0, e
	}
	return s.store.SearchStructuredCount(ctx, actor.User.ID, q)
}

// AlbumMedia 逐项沿用统计查询的授权，失效的共享相簿不能影响同一批的其他结果。
func (s *Search) AlbumMedia(ctx context.Context, actor domain.Actor, filters []domain.AlbumMediaFilter) ([]*domain.AlbumMedia, error) {
	if actor.SharedLink != nil {
		return nil, fault(domain.Forbidden, "Forbidden")
	}
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	for i, f := range filters {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.Structured != nil {
			q, err := s.structuredScope(ctx, actor, *f.Structured)
			if err != nil {
				filters[i] = domain.AlbumMediaFilter{}
				continue
			}
			filters[i].Structured = &q
		} else if f.Legacy != nil && f.Legacy.Visibility == "locked" && !elevated {
			filters[i] = domain.AlbumMediaFilter{}
		}
	}
	return s.store.SearchAlbumMedia(ctx, actor.User.ID, elevated, filters)
}
