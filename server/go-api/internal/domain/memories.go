package domain

import "time"

// MemoryData 保存原两种回忆的数据；生日才要求人物字段，不创建或修改人物。
type MemoryData struct {
	Year       int     `json:"year"`
	PersonID   *string `json:"personId,omitempty"`
	PersonName *string `json:"personName,omitempty"`
}

// MemoryAsset 是原查询未加载关联的裸资产与 PG JSON 时间；不含详情的 owner/EXIF/tags。
type MemoryAsset struct {
	Asset                                                                  AssetDetail
	CreatedText, UpdatedText, FileCreatedText, FileModifiedText, LocalText string
}

// Memory 保存持久化回忆和本次可见成员，省略日期由 HTTP DTO 映射。
type Memory struct {
	ID, OwnerID, Type                 string
	Data                              MemoryData
	Saved                             bool
	CreatedAt, UpdatedAt, MemoryAt    time.Time
	DeletedAt, SeenAt, ShowAt, HideAt *time.Time
	Assets                            []MemoryAsset
}

// MemoryCreate 保存已验证的原创建字段；AssetIDs 在应用按资产修改权限过滤后写入。
type MemoryCreate struct {
	Type                   string
	Data                   MemoryData
	Saved                  bool
	MemoryAt               time.Time
	SeenAt, ShowAt, HideAt *time.Time
	AssetIDs               []string
}

// MemoryPatch 仅允许原三个字段，nil 表示未提供，不允许显式清空日期。
type MemoryPatch struct {
	Saved            *bool
	MemoryAt, SeenAt *time.Time
}

// MemoryQuery 保存已校验过滤；LocalNow 为原 asLocalTime 的当前本地墙钟 UTC 表示，统计忽略 ID/分页。
type MemoryQuery struct {
	ID, Type        *string
	Saved, Upcoming *bool
	Trashed         bool
	For             *time.Time
	LocalNow        time.Time
	Size, Page      *int64
	Order           string
}
