package domain

// TagPatch 保留名称缺失、空字符串及颜色显式清空，父关系不能通过更新 DTO 修改。
type TagPatch struct {
	Name     *string
	Color    *string
	SetColor bool
}
