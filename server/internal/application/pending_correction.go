package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

type correctionStore interface {
	CorrectPending(context.Context, string, string, domain.PendingCorrection) (domain.PendingPlan, error)
}

// 外部库原片只能由拥有该库的管理员本人在登录会话内确认，不接受 API Key 或共享链接。
func (s *SearchPresets) CorrectPending(ctx context.Context, actor domain.Actor, preset string, command domain.PendingCorrection) (domain.PendingPlan, error) {
	store, ok := s.store.(correctionStore)
	if !ok || actor.Session == nil || actor.SharedLink != nil || actor.Key != nil || !actor.User.IsAdmin {
		return domain.PendingPlan{}, fault(domain.Forbidden, "Library owner session required")
	}
	return store.CorrectPending(ctx, actor.User.ID, preset, command)
}
