package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// Explore 在 ctx 下只返回 actor 本人的探索资产，不因管理员或相册共享扩大范围。
func (s *Search) Explore(ctx context.Context, actor domain.Actor) ([]domain.ExploreGroup, error) {
	return s.store.SearchExplore(ctx, actor.User.ID)
}

// Cities 在 ctx 下返回 actor 有效搜索范围的城市代表资产，不把管理员或共享相册扩展成额外所有者。
func (s *Search) Cities(ctx context.Context, actor domain.Actor) ([]domain.AssetDetail, error) {
	return s.store.SearchCityAssets(ctx, actor.User.ID)
}

// SearchByName 在 ctx 下搜索 actor 自己的人物命名版本，不因管理员身份扩大范围。
func (s *People) SearchByName(ctx context.Context, actor domain.Actor, name string, hidden, regular bool) ([]domain.Person, error) {
	return s.store.SearchPeopleByName(ctx, actor.User.ID, name, hidden, regular)
}

// Suggestions 在 ctx 下执行原 EXIF 建议并按请求在末尾追加 null；不会因查到空数据而省略用户要求的 null。
func (s *Search) Suggestions(ctx context.Context, actor domain.Actor, q domain.SearchSuggestion) ([]*string, error) {
	rows, e := s.store.SearchSuggestions(ctx, actor.User.ID, q)
	if e != nil {
		return nil, e
	}
	if q.IncludeNull {
		rows = append(rows, nil)
	}
	return rows, nil
}
