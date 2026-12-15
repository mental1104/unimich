package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// SmartSearchStore 沿用原数据库 CLIP 向量、资产权限筛选及余量分页，不在 Go 中迁移或复制向量索引。
type SmartSearchStore interface {
	// SmartSearchEmbedding 读取已由上层授权的 assetID 原向量；未生成向量时返回 nil，不冒充资源可读权限。
	SmartSearchEmbedding(context.Context, string) (*string, error)
	// SmartSearchLegacy 对 userID/elevated 和 query 的原范围按 embedding 余弦距离/ID 排序，保留旧页码与 stack。
	SmartSearchLegacy(context.Context, string, bool, domain.MetadataSearch, string) (domain.SearchPage, error)
	// SmartSearchStructured 对已完成资源授权的 query 排名，保留原结构化范围与 offset，不附加旧回收站默认值。
	SmartSearchStructured(context.Context, string, domain.StructuredSearch, string) (domain.SearchPage, error)
}

// HybridSearchStore 在与纯向量相同的鉴权范围内将字面证据排前；可匹配没有图像向量的资产。
type HybridSearchStore interface {
	// HybridSearchLegacy 按 userID/elevated/query 原范围组合 plan 与 embedding，再应用旧分页。
	HybridSearchLegacy(context.Context, string, bool, domain.MetadataSearch, string, domain.HybridSearchPlan) (domain.SearchPage, error)
	// HybridSearchStructured 按已授权 query 的结构化范围组合 plan 与 embedding，保留 Fork offset。
	HybridSearchStructured(context.Context, string, domain.StructuredSearch, string, domain.HybridSearchPlan) (domain.SearchPage, error)
}

type SemanticStore interface {
	SemanticIDs(context.Context, string, bool, domain.SmartSearchRequest, string, int64, int64, bool) ([]string, error)
	SemanticPrompts(context.Context, string, []string) ([]string, error)
	SemanticStatus(context.Context, *bool) (domain.SemanticProgress, error)
	SemanticFeedback(context.Context, string, string, string, *bool, bool) (bool, error)
	UnifiedItems(context.Context, string, bool, domain.SmartSearchRequest, []string, bool) ([]domain.AssetDetail, error)
}
