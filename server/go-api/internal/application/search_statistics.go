package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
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
