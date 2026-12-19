package domain

// TagPatch 保留名称缺失、空字符串及颜色显式清空，父关系不能通过更新 DTO 修改。
type TagPatch struct {
	Name     *string
	Color    *string
	SetColor bool
}

// TagUsage 仅统计本人时间线直接关联，模型概念单独列出，不冒充正式标签。
type TagUsage struct {
	DAGNode string `json:"dagNode,omitempty"`
	ID      string `json:"id"`
	Source  string `json:"source"`
	Count   int64  `json:"count"`
	Concept string `json:"concept,omitempty"`
}
