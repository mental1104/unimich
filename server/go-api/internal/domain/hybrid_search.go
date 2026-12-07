package domain

// HybridSearchQuery 保留原规范化完整文字及最多八个去重检索词；仅排名使用，不改模型编码输入。
type HybridSearchQuery struct {
	Query string
	Terms []string
}
