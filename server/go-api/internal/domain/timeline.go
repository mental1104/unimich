package domain

// TimelineBox 是已验证的 WGS84 边界；West>East 表示跨日期变更线。
type TimelineBox struct{ West, South, East, North float64 }

// TimelineQuery 保存原时间轴筛选；ScopeUsers nil 表示仅按已授权相簿过滤，不能默认为任意用户。
type TimelineQuery struct {
	UserID, AlbumID, PersonID, TagID, AssetType, Visibility, AlbumLike, Order, OrderBy string
	Favorite                                                                           *bool
	Trashed, Stacked, Partners, Coordinates, MetadataHidden                            bool
	Box                                                                                *TimelineBox
	ScopeUsers                                                                         []string
	// SharedAlbums 仅由已鉴权的本人主时间线用例开启；不从公开查询参数读取，也不授予修改权限。
	SharedAlbums bool
}

// TimelineBucketCount 是原月桶标识及实际计数，桶内无 EXIF 的资源仍可能计入此处。
type TimelineBucketCount struct {
	Bucket string `json:"timeBucket"`
	Count  int64  `json:"count"`
}
