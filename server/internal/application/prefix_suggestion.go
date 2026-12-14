package application

import (
	"context"

	"github.com/mental1104/immich/server/internal/domain"
)

type prefixSuggestionStore interface {
	SuggestPrefixes(context.Context, string, string, []string) ([]domain.PrefixSuggestion, error)
}

// SuggestPrefixes 只在本人登录会话内比较同目录图片，不返回原始向量或参考图片。
func (s *SearchPresets) SuggestPrefixes(ctx context.Context, actor domain.Actor, preset string, ids []string) ([]domain.PrefixSuggestion, error) {
	if actor.Session == nil || actor.SharedLink != nil || actor.Key != nil {
		return nil, fault(domain.Forbidden, "Login session required")
	}
	store, ok := s.store.(prefixSuggestionStore)
	if !ok {
		return nil, fault(domain.Unavailable, "Image matching unavailable")
	}
	return store.SuggestPrefixes(ctx, actor.User.ID, preset, ids)
}
