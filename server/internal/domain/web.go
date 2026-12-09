package domain

import "time"

// WebFile 是启动时登记的公开前端文件；Key仅供适配器回读，不接受HTTP提供的磁盘路径。
type WebFile struct {
	Key, Name  string
	Size       int64
	ModifiedAt time.Time
}

// WebMetadata 是未加密分享页公开的OpenGraph资料，不包含用户身份或未分享媒体。
type WebMetadata struct{ Title, Description, ImageURL string }
