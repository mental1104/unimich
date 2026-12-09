package domain

import "time"

// Activity 保存单条相簿/资产反应及公开用户映射所需数据；资产与评论可为空。
type Activity struct {
	// ProfileChangedText 保留原 SQL JSON 用户嵌套的微秒时间文本。
	ProfileChangedText string
	ID                 string
	AssetID            *string
	Comment            *string
	CreatedAt          time.Time
	Liked              bool
	User               User
}

// ActivityQuery 区分未指定资产与仅相簿级活动；Liked nil 表示全部反应。
type ActivityQuery struct {
	AlbumID   string
	AssetID   *string
	UserID    *string
	AlbumOnly bool
	Liked     *bool
}

// ActivityCreate 是已验证的反应输入；点赞 Comment 必须为空，评论保留原文空白。
type ActivityCreate struct {
	AlbumID string
	AssetID *string
	Comment *string
	Liked   bool
}

// ActivityStatistics 是排除已删除用户/资产和锁定资产后的反应数量。
type ActivityStatistics struct {
	Comments int64 `json:"comments"`
	Likes    int64 `json:"likes"`
}
