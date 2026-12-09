package domain

import "time"

// Album 是相册持久化模型，不包含具体查询或 HTTP 类型；删除相册不会删除所引用资产。
type Album struct {
	ID, Name, Order                     string
	Description, GroupName, ThumbnailID *string
	CreatedAt, UpdatedAt                time.Time
	ActivityEnabled                     bool
}

// AlbumMember 表示一个用户在相册中的角色，User 只映射公开资料字段。
type AlbumMember struct {
	User User
	Role string
}

// AlbumMembership 是创建或变更成员的输入，Role 为 owner/editor/viewer。
type AlbumMembership struct{ UserID, Role string }

// AlbumCreate 是创建相册的完整事务输入，AssetIDs 已由应用层筛选访问权限。
type AlbumCreate struct {
	Name, Order string
	Description *string
	AssetIDs    []string
	Members     []AlbumMembership
}

// AlbumPatch 保留 nullable 字段是否出现，TagIDs 为 nil 时不修改标签，空列表表示清空。
type AlbumPatch struct {
	Name, Description, GroupName, ThumbnailID, Order *string
	SetDescription, SetGroupName                     bool
	ActivityEnabled                                  *bool
	TagIDs                                           []string
}

// AlbumQuery 表达列表过滤，AssetID 非 nil 时按原规则忽略其他查询条件。
type AlbumQuery struct {
	ID, Name, AssetID *string
	Owned, Shared     *bool
}

// AlbumMetadata 是实际资产聚合结果，日期为空时不在响应中输出。
type AlbumMetadata struct {
	Count                    int64
	Start, End, LastModified *time.Time
}

// AlbumContributor 保存用户对相册的未删除资产贡献数量。
type AlbumContributor struct {
	UserID string `json:"userId"`
	Count  int64  `json:"assetCount"`
}

// Tag 保留显示名称来源的完整 Value 路径，以及可省略的父关系和颜色。
type Tag struct {
	// CreatedText/UpdatedText 只用于嵌套 PG JSON，普通 CRUD 保留 JS 日期。
	CreatedText, UpdatedText string
	ID, Value                string
	ParentID, Color          *string
	CreatedAt, UpdatedAt     time.Time
}

// AlbumView 汇总真实相册、成员、资产统计和可选标签，不在领域模型中携带共享链接凭据。
type AlbumView struct {
	Album         Album
	Members       []AlbumMember
	Metadata      AlbumMetadata
	HasSharedLink bool
	Tags          []Tag
	Contributors  []AlbumContributor
}

// BulkIDResult 保留输入顺序与逐项错误；Error 为空时省略，不能把重复写入计作成功。
type BulkIDResult struct {
	ID      string `json:"id"`
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
}

// AlbumStatistics 保存基于真实可见相册列表的拥有、共享及未共享数量。
type AlbumStatistics struct {
	Owned     int64 `json:"owned"`
	Shared    int64 `json:"shared"`
	NotShared int64 `json:"notShared"`
}

// MapMarker 保存一个资源的完整坐标与可空地名，不用 MIME 或文件名伪造位置。
type MapMarker struct {
	ID      string  `json:"id"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	City    *string `json:"city"`
	State   *string `json:"state"`
	Country *string `json:"country"`
}
