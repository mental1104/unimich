package domain

import "time"

// SessionCreate 表示派生会话输入；到期时间由应用层生成，ParentID 建立可审计的父关系。
type SessionCreate struct {
	UserID, ParentID, DeviceType, DeviceOS string
	Hash                                   []byte
	ExpiresAt                              *time.Time
}

// CalendarQuery 使用 UTC 左闭右开区间，Taken 为真时统计拍摄时间，反之统计上传时间。
type CalendarQuery struct {
	From, Until time.Time
	Taken       bool
}

// DayCount 是指定 UTC 日期的真实资源数量，不包含前端补出的零值日期。
type DayCount struct {
	Date  time.Time
	Count int64
}

// AssetStatistics 保存图片/视频及其他类型的计数，Total 包含所有资产类型。
type AssetStatistics struct {
	Images int64 `json:"images"`
	Videos int64 `json:"videos"`
	Total  int64 `json:"total"`
}

// AssetStatisticsQuery 保存明确提供的过滤条件；nil 表示使用原默认过滤。
type AssetStatisticsQuery struct {
	Visibility *string
	Favorite   *bool
	Trashed    bool
}

// CalendarSeries 包含客户端可直接显示的连续日期、零值和总数。
type CalendarSeries struct {
	From   string        `json:"from"`
	To     string        `json:"to"`
	Series []CalendarDay `json:"series"`
	Total  int64         `json:"totalCount"`
}

// CalendarDay 是连续日历中的单个 UTC 日期及数量。
type CalendarDay struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}
