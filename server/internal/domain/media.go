package domain

import "time"

// StagedMedia 是本次请求新建的落盘文件；Path 不进入 HTTP 响应，Hash 为内容 SHA-1。
type StagedMedia struct {
	// Multipart 仅由完整文件上传入口设置。免传及内部编辑必须保留原覆盖检查。
	Multipart        bool `json:"-"`
	Path, Name, Type string
	Hash             []byte
	Evidence         *ContentEvidence
	Size             int64
}

// MediaCreate 保存通过边界校验的上传属性，文件来自本请求，时间保留客户端提供的瞬间。
type MediaCreate struct {
	// Only personal, non-shared uploads may join an editor project.
	PersonalUpload bool `json:"-"`
	// Content 由同步内容验证流程填写，asset 与版本引用必须在同一事务提交。
	Content               *ContentBinding
	File                  StagedMedia
	Sidecar               *StagedMedia
	CreatedAt, ModifiedAt time.Time
	Favorite              bool
	Visibility            string
	Duration              *int32
	Metadata              []Metadata
	// MotionID是上传DTO明确提供的Live Photo视频；权限和类型须在写入新资产前验证。
	MotionID *string
	// LibraryID仅由已验证外部备份分支填入，不从公开上传DTO读取。
	LibraryID *string
}

// MediaResult 是创建或判重的公开返回，不暴露存储路径和哈希。
type MediaResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// BackupUploadGate 仅描述当前请求用户是否为配置库所有者及原暂停开关，不授予库路径写入权限。
type BackupUploadGate struct{ Owner, UploadsPaused, VideosPaused bool }

// BackupUploadTarget 来自服务端配置和实际库记录；文件端口再解析真实路径，不能由HTTP指定。
type BackupUploadTarget struct {
	LibraryID, Root, HistoricalRoot, TimeZone, MinMonth, SnapshotRoot string
	ImportPaths, ExclusionPatterns                                    []string
}

// BackupPublication 只记录本请求新发布的目标，供持锁失败回收，不包含既有文件。
type BackupPublication struct {
	OriginalPath string
	SidecarPath  *string
}

// BackupUploadCapture 固定新发布文件的可信来源及可选私有快照；签名描述真实快照inode状态。
type BackupUploadCapture struct {
	Recovery                        []byte
	SnapshotPath, SnapshotSignature string
}
