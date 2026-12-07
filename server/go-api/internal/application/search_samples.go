package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// LegacyRandom 在 ctx 下应用 actor 的原旧版个人/伙伴范围；相册不扩大该范围，不做目录文字分流。
func (s *Search) LegacyRandom(ctx context.Context, actor domain.Actor, q domain.MetadataSearch) ([]domain.AssetDetail, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	if q.Visibility == "locked" && !elevated {
		return nil, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	return s.store.SearchLegacyRandom(ctx, actor.User.ID, elevated, q)
}

// StructuredRandom 在 ctx 下先应用 actor 的锁定和相册分支策略，再执行真正随机抽样。
func (s *Search) StructuredRandom(ctx context.Context, actor domain.Actor, q domain.StructuredSearch) ([]domain.AssetDetail, error) {
	q, e := s.structuredScope(ctx, actor, q)
	if e != nil {
		return nil, e
	}
	return s.store.SearchStructuredRandom(ctx, actor.User.ID, q)
}

// Large 在 ctx 下为 actor 读取 q/minFileSize 约束的大资产；不应用随机推荐的评级过滤。
func (s *Search) Large(ctx context.Context, actor domain.Actor, q domain.MetadataSearch, minFileSize int64) ([]domain.AssetDetail, error) {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	if q.Visibility == "locked" && !elevated {
		return nil, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	return s.store.SearchLarge(ctx, actor.User.ID, elevated, q, minFileSize)
}
