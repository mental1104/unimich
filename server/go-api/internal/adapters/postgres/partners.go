package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PartnerExists 在 ctx 下查询 byID -> withID，activeOnly 区分查询/删除与更新权限的原过滤。
func (s *MediaStore) PartnerExists(ctx context.Context, byID, withID string, activeOnly bool) (bool, error) {
	return s.q.PartnerExists(ctx, sqlcgen.PartnerExistsParams{ByID: byID, WithID: withID, ActiveOnly: activeOnly})
}

// ActivePartnerUser 在 ctx 下查询 id，不接受软删除用户。
func (s *MediaStore) ActivePartnerUser(ctx context.Context, id string) (bool, error) {
	return s.q.ActivePartnerUser(ctx, id)
}

// Partners 在 ctx 下读取 userID 的 outgoing 方向，返回非 nil 对端列表，不自行排序。
func (s *MediaStore) Partners(ctx context.Context, userID string, outgoing bool) ([]domain.Partner, error) {
	rows, e := s.q.ListPartners(ctx, sqlcgen.ListPartnersParams{Outgoing: outgoing, UserID: userID})
	result := make([]domain.Partner, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.Partner{User: userModel(r.User), ProfileChangedText: r.ProfileChangedText, InTimeline: r.Partner.InTimeline})
	}
	return result, e
}

// partnerView 在 ctx 下加载 byID/withID 指定方向对端，保留原嵌套用户时间文本。
func (s *MediaStore) partnerView(ctx context.Context, byID, withID string, outgoing bool) (domain.Partner, error) {
	r, e := s.q.PartnerView(ctx, sqlcgen.PartnerViewParams{ByID: byID, WithID: withID, Outgoing: outgoing})
	return domain.Partner{User: userModel(r.User), ProfileChangedText: r.ProfileChangedText, InTimeline: r.Partner.InTimeline}, e
}

// CreatePartner 在 ctx 下先保存 byID -> withID 再加载接收者；不掩盖并发唯一键错误。
func (s *MediaStore) CreatePartner(ctx context.Context, byID, withID string) (domain.Partner, error) {
	if e := s.q.InsertPartner(ctx, sqlcgen.InsertPartnerParams{SharedById: byID, SharedWithId: withID}); e != nil {
		return domain.Partner{}, e
	}
	return s.partnerView(ctx, byID, withID, true)
}

// SetPartnerTimeline 在 ctx 下修改 byID -> withID 的 inTimeline 并加载发送者，沿用源非事务阶段。
func (s *MediaStore) SetPartnerTimeline(ctx context.Context, byID, withID string, inTimeline bool) (domain.Partner, error) {
	if e := s.q.SetPartnerTimeline(ctx, sqlcgen.SetPartnerTimelineParams{SharedById: byID, SharedWithId: withID, InTimeline: inTimeline}); e != nil {
		return domain.Partner{}, e
	}
	return s.partnerView(ctx, byID, withID, false)
}

// DeletePartner 在 ctx 下删除 byID -> withID，原数据库审计触发器保持工作。
func (s *MediaStore) DeletePartner(ctx context.Context, byID, withID string) error {
	return s.q.DeletePartner(ctx, sqlcgen.DeletePartnerParams{SharedById: byID, SharedWithId: withID})
}
