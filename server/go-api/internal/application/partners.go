package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Partners 实现即时单向共享，不引入原协议没有的邀请/接受流程。
type Partners struct{ store ports.PartnerStore }

// NewPartners 为 store 构造用例，不启动后台任务或迁移。
func NewPartners(store ports.PartnerStore) *Partners { return &Partners{store: store} }

// List 在 ctx 下返回 actor 的 outgoing 方向对端，路由须拒绝分享链接身份。
func (s *Partners) List(ctx context.Context, actor domain.Actor, outgoing bool) ([]domain.Partner, error) {
	return s.store.Partners(ctx, actor.User.ID, outgoing)
}

// Create 在 ctx 下建立 actor -> target；先判断重复再查用户，不额外禁止原服务允许的本人共享。
func (s *Partners) Create(ctx context.Context, actor domain.Actor, target string) (domain.Partner, error) {
	exists, e := s.store.PartnerExists(ctx, actor.User.ID, target, true)
	if e != nil {
		return domain.Partner{}, e
	}
	if exists {
		return domain.Partner{}, fault(domain.Invalid, "Partner already exists")
	}
	valid, e := s.store.ActivePartnerUser(ctx, target)
	if e != nil {
		return domain.Partner{}, e
	}
	if !valid {
		return domain.Partner{}, fault(domain.Invalid, "Invalid user")
	}
	return s.store.CreatePartner(ctx, actor.User.ID, target)
}

// Update 在 ctx 下只允许 actor 作为接收者修改 source 的 inTimeline，不允许发送者替接收者设置。
func (s *Partners) Update(ctx context.Context, actor domain.Actor, source string, inTimeline bool) (domain.Partner, error) {
	exists, e := s.store.PartnerExists(ctx, source, actor.User.ID, false)
	if e != nil {
		return domain.Partner{}, e
	}
	if !exists {
		return domain.Partner{}, fault(domain.Invalid, "Not found or no partner.update access")
	}
	return s.store.SetPartnerTimeline(ctx, source, actor.User.ID, inTimeline)
}

// Remove 在 ctx 下仅撤销 actor -> target，重复删除保持原 Partner not found 错误。
func (s *Partners) Remove(ctx context.Context, actor domain.Actor, target string) error {
	exists, e := s.store.PartnerExists(ctx, actor.User.ID, target, true)
	if e != nil {
		return e
	}
	if !exists {
		return fault(domain.Invalid, "Partner not found")
	}
	return s.store.DeletePartner(ctx, actor.User.ID, target)
}
