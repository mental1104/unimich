package domain

import "time"

// Preferences 是用户偏好的完整业务值；各项与既有 metadata 的 JSON 键相同。
type Preferences struct {
	Albums             AlbumPreferences         `json:"albums"`
	Folders            SidebarPreferences       `json:"folders"`
	Memories           MemoryPreferences        `json:"memories"`
	People             PeoplePreferences        `json:"people"`
	SharedLinks        SidebarPreferences       `json:"sharedLinks"`
	Ratings            EnabledPreferences       `json:"ratings"`
	Tags               SidebarPreferences       `json:"tags"`
	EmailNotifications EmailPreferences         `json:"emailNotifications"`
	Download           DownloadPreferences      `json:"download"`
	Purchase           PurchasePreferences      `json:"purchase"`
	Cast               CastPreferences          `json:"cast"`
	RecentlyAdded      RecentlyAddedPreferences `json:"recentlyAdded"`
}

// AlbumPreferences 保存相册默认排序。
type AlbumPreferences struct {
	DefaultAssetOrder string `json:"defaultAssetOrder"`
}

// SidebarPreferences 保存功能开关和 Web 侧栏开关。
type SidebarPreferences struct {
	Enabled    bool `json:"enabled"`
	SidebarWeb bool `json:"sidebarWeb"`
}

// EnabledPreferences 保存单一功能开关。
type EnabledPreferences struct {
	Enabled bool `json:"enabled"`
}

// MemoryPreferences 的 Duration 以秒计，必须大于零。
type MemoryPreferences struct {
	Enabled    bool  `json:"enabled"`
	Duration   int64 `json:"duration"`
	SidebarWeb bool  `json:"sidebarWeb"`
}

// PeoplePreferences 保存人脸显示阈值和编辑传播范围。
type PeoplePreferences struct {
	Enabled        bool   `json:"enabled"`
	SidebarWeb     bool   `json:"sidebarWeb"`
	MinimumFaces   int64  `json:"minimumFaces"`
	UpdateStrategy string `json:"updateStrategy"`
}

// EmailPreferences 保存邮件与相册通知开关。
type EmailPreferences struct {
	Enabled     bool `json:"enabled"`
	AlbumInvite bool `json:"albumInvite"`
	AlbumUpdate bool `json:"albumUpdate"`
}

// DownloadPreferences 的 ArchiveSize 以字节计，必须大于零。
type DownloadPreferences struct {
	ArchiveSize           int64 `json:"archiveSize"`
	IncludeEmbeddedVideos bool  `json:"includeEmbeddedVideos"`
}

// PurchasePreferences 保存支持标识和隐藏购买按钮的日期字符串。
type PurchasePreferences struct {
	ShowSupportBadge   bool   `json:"showSupportBadge"`
	HideBuyButtonUntil string `json:"hideBuyButtonUntil"`
}

// CastPreferences 保存 Google Cast 开关。
type CastPreferences struct {
	GCastEnabled bool `json:"gCastEnabled"`
}

// RecentlyAddedPreferences 保存最近添加页面侧栏开关。
type RecentlyAddedPreferences struct {
	SidebarWeb bool `json:"sidebarWeb"`
}

// DefaultPreferences 返回独立默认值，日期使用本进程时区生成，保持既有 JavaScript 本地日期语义。
func DefaultPreferences() Preferences {
	return Preferences{Albums: AlbumPreferences{"desc"}, Memories: MemoryPreferences{Enabled: true, Duration: 5}, People: PeoplePreferences{Enabled: true, MinimumFaces: 3, UpdateStrategy: "everyone"}, SharedLinks: SidebarPreferences{Enabled: true}, EmailNotifications: EmailPreferences{true, true, true}, Download: DownloadPreferences{ArchiveSize: 4 * 1024 * 1024 * 1024}, Purchase: PurchasePreferences{true, time.Date(2022, 2, 12, 0, 0, 0, 0, time.Local).UTC().Format("2006-01-02T15:04:05.000Z")}}
}

// PreferencesPatch 的指针区分省略与显式 false/0，嵌套对象仅修改已出现的字段。
type PreferencesPatch struct {
	Albums             *AlbumPreferencesPatch         `json:"albums,omitempty"`
	Folders            *SidebarPreferencesPatch       `json:"folders,omitempty"`
	Memories           *MemoryPreferencesPatch        `json:"memories,omitempty"`
	People             *PeoplePreferencesPatch        `json:"people,omitempty"`
	SharedLinks        *SidebarPreferencesPatch       `json:"sharedLinks,omitempty"`
	Ratings            *EnabledPreferencesPatch       `json:"ratings,omitempty"`
	Tags               *SidebarPreferencesPatch       `json:"tags,omitempty"`
	EmailNotifications *EmailPreferencesPatch         `json:"emailNotifications,omitempty"`
	Download           *DownloadPreferencesPatch      `json:"download,omitempty"`
	Purchase           *PurchasePreferencesPatch      `json:"purchase,omitempty"`
	Cast               *CastPreferencesPatch          `json:"cast,omitempty"`
	RecentlyAdded      *RecentlyAddedPreferencesPatch `json:"recentlyAdded,omitempty"`
}

// AlbumPreferencesPatch 仅更新已指定的排序。
type AlbumPreferencesPatch struct {
	DefaultAssetOrder *string `json:"defaultAssetOrder,omitempty"`
}

// SidebarPreferencesPatch 仅更新已指定的功能及侧栏开关。
type SidebarPreferencesPatch struct {
	Enabled    *bool `json:"enabled,omitempty"`
	SidebarWeb *bool `json:"sidebarWeb,omitempty"`
}

// EnabledPreferencesPatch 仅更新显式给出的开关。
type EnabledPreferencesPatch struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// MemoryPreferencesPatch 保存回忆偏好的部分修改，Duration 以秒计。
type MemoryPreferencesPatch struct {
	Enabled    *bool  `json:"enabled,omitempty"`
	Duration   *int64 `json:"duration,omitempty"`
	SidebarWeb *bool  `json:"sidebarWeb,omitempty"`
}

// PeoplePreferencesPatch 保存人脸偏好的部分修改。
type PeoplePreferencesPatch struct {
	Enabled        *bool   `json:"enabled,omitempty"`
	SidebarWeb     *bool   `json:"sidebarWeb,omitempty"`
	MinimumFaces   *int64  `json:"minimumFaces,omitempty"`
	UpdateStrategy *string `json:"updateStrategy,omitempty"`
}

// EmailPreferencesPatch 保存通知偏好的部分修改。
type EmailPreferencesPatch struct {
	Enabled     *bool `json:"enabled,omitempty"`
	AlbumInvite *bool `json:"albumInvite,omitempty"`
	AlbumUpdate *bool `json:"albumUpdate,omitempty"`
}

// DownloadPreferencesPatch 保存下载偏好的部分修改，ArchiveSize 以字节计。
type DownloadPreferencesPatch struct {
	ArchiveSize           *int64 `json:"archiveSize,omitempty"`
	IncludeEmbeddedVideos *bool  `json:"includeEmbeddedVideos,omitempty"`
}

// PurchasePreferencesPatch 保存支持标识及日期的部分修改。
type PurchasePreferencesPatch struct {
	ShowSupportBadge   *bool   `json:"showSupportBadge,omitempty"`
	HideBuyButtonUntil *string `json:"hideBuyButtonUntil,omitempty"`
}

// CastPreferencesPatch 保存投屏偏好的部分修改。
type CastPreferencesPatch struct {
	GCastEnabled *bool `json:"gCastEnabled,omitempty"`
}

// RecentlyAddedPreferencesPatch 保存最近添加侧栏的部分修改。
type RecentlyAddedPreferencesPatch struct {
	SidebarWeb *bool `json:"sidebarWeb,omitempty"`
}
