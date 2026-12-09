package domain

import "time"

// SharedLink 保存原分享记录；Key/Password 只在协议要求的响应或内存认证中使用，禁止写诊断日志。
type SharedLink struct {
	ID, UserID, Type                         string
	Description, Password, Slug, AlbumID     *string
	Key                                      []byte
	CreatedAt                                time.Time
	ExpiresAt                                *time.Time
	AllowUpload, AllowDownload, ShowMetadata bool
}

// SharedLinkPatch 区分 nullable 字段的省略/清空；原 PATCH 的 slug 省略仍清空，不使用 SetSlug。
type SharedLinkPatch struct {
	Description, Password, Slug              *string
	ExpiresAt                                *time.Time
	SetDescription, SetPassword, SetExpires  bool
	AllowUpload, AllowDownload, ShowMetadata *bool
}

// SharedLinkCreate 是经过 DTO 检查的创建输入，Key 由应用产生，资产/相簿权限仍须应用检查。
type SharedLinkCreate struct {
	Link     SharedLink
	AssetIDs []string
}

// SharedLinkView 复用嵌套资产的 PG 日期投影，标签不加载；Mutation/List/Detail 的加载规则由 store 保留。
type SharedLinkView struct {
	Link   SharedLink
	Assets []StackMember
	Album  *SharedAlbum
}

// SharedAlbum 保留嵌套相簿原 JSON 时间及仅 owner 成员；HasMetadata 控制 get/me 与列表的聚合差异。
type SharedAlbum struct {
	View                     AlbumView
	CreatedText, UpdatedText string
	ProfileDates             map[string]string
	HasMetadata              bool
}

// SharedProjection 指定原仓库的三种响应查询，不把列表封面当完整资产集合。
type SharedProjection int

const (
	SharedMutation SharedProjection = iota
	SharedDetail
	SharedList
)

// SharedAssetResult 是分享接口沿用的 assetId 字段，与普通 bulk id 响应不同。
type SharedAssetResult struct {
	AssetID string `json:"assetId"`
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
}
