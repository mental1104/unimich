package domain

import "time"

// VersionRecord 是原 worker 维护的版本历史，不由 API 启动时写入。
type VersionRecord struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	Version   string    `json:"version"`
}

// ServerUserUsage 保留服务器统计中的用户/配额与按媒体类型用量；外部库只计数量。
type ServerUserUsage struct {
	UserID      string `json:"userId"`
	UserName    string `json:"userName"`
	QuotaSize   *int64 `json:"quotaSizeInBytes"`
	Photos      int64  `json:"photos"`
	Videos      int64  `json:"videos"`
	Usage       int64  `json:"usage"`
	UsagePhotos int64  `json:"usagePhotos"`
	UsageVideos int64  `json:"usageVideos"`
}

// ServerUsage 汇总真实资源并保留用户列表顺序。
type ServerUsage struct {
	Photos      int64             `json:"photos"`
	Videos      int64             `json:"videos"`
	Usage       int64             `json:"usage"`
	UsagePhotos int64             `json:"usagePhotos"`
	UsageVideos int64             `json:"usageVideos"`
	Users       []ServerUserUsage `json:"usageByUser"`
}

// DiskUsage 表示媒体库所在文件系统的字节数，Free 含普通用户不可使用的保留空间。
type DiskUsage struct{ Available, Free, Total uint64 }

// ServerToolVersions 是当前镜像原生依赖的构建版本；不把Go进程标为Node，也不从远端服务借用版本。
type ServerToolVersions struct{ FFmpeg, Libvips, ExifTool, ImageMagick string }
