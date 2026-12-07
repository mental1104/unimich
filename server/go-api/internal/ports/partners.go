package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PartnerStore 维护原单向共享表；ctx 取消传播到查询，不改变用户或媒体。
type PartnerStore interface {
	// PartnerExists 查询 byID -> withID，activeOnly 决定是否要求两端用户未软删除。
	PartnerExists(ctx context.Context, byID, withID string, activeOnly bool) (bool, error)
	// ActivePartnerUser 判断 id 是否为未软删除用户。
	ActivePartnerUser(ctx context.Context, id string) (bool, error)
	// Partners 按 outgoing 选择 userID 的传出或传入关系，返回非 nil 列表。
	Partners(ctx context.Context, userID string, outgoing bool) ([]domain.Partner, error)
	// CreatePartner 保存 byID -> withID 并读取接收者资料，默认时间线关闭。
	CreatePartner(ctx context.Context, byID, withID string) (domain.Partner, error)
	// SetPartnerTimeline 修改 byID -> withID 的 inTimeline，再读取发送者资料。
	SetPartnerTimeline(ctx context.Context, byID, withID string, inTimeline bool) (domain.Partner, error)
	// DeletePartner 删除精确 byID -> withID，保留反向共享关系。
	DeletePartner(ctx context.Context, byID, withID string) error
}
