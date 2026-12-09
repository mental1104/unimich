package domain

// ExploreGroup 保存原探索字段及实际关联资产；城市值和上传时间由资产本身映射，不另外生成推荐。
type ExploreGroup struct {
	Field  string
	Assets []AssetDetail
}

// SearchSuggestion 保存原六种建议类型及可选字符串过滤；空字符串与原 truthy 判断一样不施加过滤。
type SearchSuggestion struct {
	Type, Country, State, Make, Model, LensModel string
	IncludeNull                                  bool
}
