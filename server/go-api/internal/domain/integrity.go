package domain

import "time"

// IntegrityItem 对应原报告行，空资产引用保留 null，不隐藏原 API 实际返回的 createdAt。
type IntegrityItem struct {
	ID          string
	Type        string
	Path        string
	CreatedAt   time.Time
	AssetID     *string
	FileAssetID *string
}

// IntegrityQuery 保留原分页参数，Cursor 的非 UUID 值仍由数据库决定失败语义。
type IntegrityQuery struct {
	Type   string
	Cursor *string
	Limit  int64
}

// IntegrityPage 为有序报告项与下一页首行 ID，最后一页不输出 nextCursor。
type IntegrityPage struct {
	Items      []IntegrityItem
	NextCursor *string
}
