package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// SearchUnicode 复用原 ICU 词边界与国家显示名，不发翻译请求或对业务筛选做改写。
type SearchUnicode interface {
	// Lower 为不含 NUL 的原 PostgreSQL 地名保留默认小写语义；不做 NFKC 或 trim。
	Lower(context.Context, []string) ([]string, error)
	// HybridQuery 在 ctx 下为 input 生成原 NFKC/小写/分词计划，错误不回退到不同排名算法。
	HybridQuery(context.Context, string) (domain.HybridSearchQuery, error)
	// CountryNames 为规范化 term 返回同一区域的中英文名，普通词返回空切片；不转移内部缓存所有权。
	CountryNames(context.Context, string) ([]string, error)
}
