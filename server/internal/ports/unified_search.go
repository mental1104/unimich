package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// UnifiedSearchStore 复用原授权范围；文字按渠道游标查询，智能近邻候选不包含任何文字命中。
type UnifiedSearchStore interface {
	UnifiedShuffleBase(context.Context, string, bool, domain.SmartSearchRequest, string) ([]string, error)
	UnifiedLatestText(context.Context, string, bool, domain.SmartSearchRequest) (*string, error)
	UnifiedText(context.Context, string, bool, domain.SmartSearchRequest, domain.UnifiedPosition) (domain.UnifiedTextPage, error)
	UnifiedCandidates(context.Context, string, bool, domain.SmartSearchRequest, string, int64) (domain.UnifiedCandidates, error)
	UnifiedItems(context.Context, string, bool, domain.SmartSearchRequest, []string, bool) ([]domain.AssetDetail, error)
}

// UnifiedSearchCache 的会话和结果共用固定TTL；分批List读取不将全量结果搬入API内存。
type UnifiedSearchCache interface {
	Create(context.Context, domain.UnifiedSession) error
	Load(context.Context, string) (*domain.UnifiedSession, error)
	Claim(context.Context, string, string, int64) (bool, error)
	Renew(context.Context, string, string) (bool, error)
	Append(context.Context, string, string, []string) error
	Advance(context.Context, string, string, int64, bool) error
	Finish(context.Context, string, string, string) error
	Read(context.Context, string, int64, int64) ([]string, error)
	Delete(context.Context, string) error
}
