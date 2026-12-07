package domain

// DownloadSelection 保留 assetIds/albumId/userId 的出现状态；空资产列表优先于其他 selector。
type DownloadSelection struct {
	AssetIDs        []string
	AlbumID, UserID *string
	ArchiveSize     int64
}

// DownloadAsset 保存流式规划所需的大小及 Live Photo 关系，不向客户端提供原片路径。
type DownloadAsset struct {
	ID           string
	Size         int64
	MotionID     *string
	OriginalPath string
}

// DownloadArchive 保存原分组算法的实际累计大小，允许一个超目标资产所在分组超过 archiveSize。
type DownloadArchive struct {
	Size     int64    `json:"size"`
	AssetIDs []string `json:"assetIds"`
}

// DownloadPlan 是对原有资产/相册/时间线数据计算出的下载分组。
type DownloadPlan struct {
	TotalSize int64             `json:"totalSize"`
	Archives  []DownloadArchive `json:"archives"`
}

// ArchiveEntry 保存已授权并选择编辑/原片版本的精确路径和 ZIP 内显示名。
type ArchiveEntry struct {
	Path, Name string
	// BackupMetadata非nil时要求先恢复手机完整字节，不能直接归档共用源文件。
	BackupMetadata []byte
}
