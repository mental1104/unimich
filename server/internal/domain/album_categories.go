package domain

// AlbumCategory 是用户自己的大组，不代表相簿共享实体或原片目录。
type AlbumCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AlbumCategoryGroup 保存当前用户可见相簿组的个人分类映射，空名称表示未分组相簿。
type AlbumCategoryGroup struct {
	GroupName  string `json:"groupName"`
	CategoryID string `json:"categoryId"`
}

// AlbumCategoryState 是原两个数组的公开形状，虚拟默认大组不持久化。
type AlbumCategoryState struct {
	TimelineExclusions []string             `json:"timelineExclusions,omitempty"`
	HeadingOrders      map[string][]string  `json:"headingOrders,omitempty"`
	Headings           map[string]string    `json:"headings,omitempty"`
	Labels             map[string]string    `json:"labels,omitempty"`
	Categories         []AlbumCategory      `json:"categories"`
	Groups             []AlbumCategoryGroup `json:"groups"`
}
