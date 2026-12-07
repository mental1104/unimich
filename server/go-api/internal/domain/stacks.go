package domain

// StackView 保存原堆叠及本次查询可见成员；TagsLoaded 区分创建/搜索未加载 tags 与详情空列表。
type StackView struct {
	ID, PrimaryID string
	Members       []StackMember
	TagsLoaded    bool
}

// StackMember 保留原 PostgreSQL JSON 日期文本，避免嵌套资源的时区/精度被重新格式化。
type StackMember struct {
	Asset                                                                  AssetDetail
	CreatedText, UpdatedText, FileCreatedText, FileModifiedText, LocalText string
	Tags                                                                   []StackTag
}

// StackTag 是嵌套查询的标签及原日期文本，不使用独立 tag API 的 JS Date 格式。
type StackTag struct {
	Tag                      Tag
	CreatedText, UpdatedText string
}

// StackMembership 表示资产的实际归属；StackID/PrimaryID 可空，不把未叠放资产当成空组。
type StackMembership struct{ StackID, PrimaryID *string }
