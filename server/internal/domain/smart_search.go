package domain

import "encoding/json"

// SmartSearchRequest 保存两种既有搜索形状；FilterJSON 仅是已验证且按原 schema 排序的 Fork 摘要输入，不用于 SQL。
// Legacy 与 Structured 的选择由 IsStructured 标记，Fork 只由独立端点设置，客户端不能自行改变。
type SmartSearchRequest struct {
	Candidates               bool
	Query, AssetID, Language *string
	Legacy                   MetadataSearch
	Structured               StructuredSearch
	IsStructured, Fork       bool
	FilterJSON               json.RawMessage
	Continuation             *string
	LegacyPage               *int64
}

// SmartSearchResult 保存真实本页及原两种分页字段；单页向量模式的两个指针均为 nil。
type SmartSearchResult struct {
	Page                 SearchPage
	NextPage, NextCursor *string
}

// HybridSearchTerm 将同一词的区域别名绑定在一起，SQL 适配器另外沿原 GeoNames 数据读取地名别名。
type HybridSearchTerm struct {
	Text         string
	CountryNames []string
}

// HybridSearchPlan 是已规范化的字面排名计划，不授予任何资产访问权限。
type HybridSearchPlan struct {
	Query string
	Terms []HybridSearchTerm
}
