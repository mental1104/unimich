package domain

import "time"

// TextEncodingRequest 是原 CLIP 文本请求；Language=nil 表示未提供，空字符串保留为显式语言值。
// Query 由 HTTP DTO 负责裁剪空白，编码器不翻译或改写原文。
type TextEncodingRequest struct {
	ModelName string
	Query     string
	Language  *string
}

// MachineLearningEndpoints 保存原模型服务和可用性检查设置，不包含模型选择或用户搜索权限。
// URLs 保留原配置顺序及重复项；Interval/Timeout 是健康检查时长，预测每端点仍为原固定两分钟。
type MachineLearningEndpoints struct {
	Enabled             bool
	URLs                []string
	AvailabilityEnabled bool
	Interval            time.Duration
	Timeout             time.Duration
}

// TextEmbeddingCacheEntry 是原持久缓存格式，只保存请求摘要和模型/语言/向量，不保存查询明文。
type TextEmbeddingCacheEntry struct {
	CacheKey      string
	CacheRevision string
	ModelName     string
	Language      *string
	Embedding     string
	LastUsedAt    time.Time
}
