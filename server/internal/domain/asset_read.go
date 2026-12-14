package domain

import (
	"time"

	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/histogram"
	"github.com/mental1104/immich/server/internal/whitebalance"
)

// AssetDetail 保存既有资产及已加载关系，不直接作为 HTTP DTO 序列化。
type AssetDetail struct {
	ID, OwnerID, Type, OriginalPath, OriginalName, Visibility          string
	CreatedAt, UpdatedAt, FileCreatedAt, FileModifiedAt, LocalDateTime time.Time
	LibraryID, LivePhotoVideoID, DuplicateID                           *string
	DeletedAt                                                          *time.Time
	Duration, Width, Height                                            *int32
	Hash, Thumbhash                                                    []byte
	Favorite, Offline, Edited                                          bool
	Owner                                                              User
	EXIF                                                               *AssetEXIF
	Tags                                                               []Tag
	People                                                             []AssetPerson
	Stack                                                              *AssetStack
	Tasks                                                              []AssetTask
}

// AssetEXIF 是详情公开的 EXIF 子集，空字段保留 null，不含原恢复资料或隐藏的路径。
type AssetEXIF struct {
	WhiteBalance                                                                                      *whitebalance.Info
	Capture                                                                                           *capture.Result
	Histogram                                                                                         *AssetHistogram
	Make, Model, Orientation, LensModel, ExposureTime, TimeZone, City, State, Country, ProjectionType *string
	Width, Height, ISO, Rating                                                                        *int32
	Size                                                                                              *int64
	FNumber, FocalLength, Latitude, Longitude                                                         *float64
	OriginalAt, ModifiedAt                                                                            *string
	Description                                                                                       string
}

// AssetHistogram 的端点比例与通道数组来自相同统计版本。
type AssetHistogram struct {
	histogram.Result
	Luma0Ratio   float64 `json:"luma0Ratio"`
	Luma255Ratio float64 `json:"luma255Ratio"`
}

// AssetPerson 保存当前浏览者自己的命名人物版本，其他用户的人物名称不可泄露。
type AssetPerson struct {
	ID, Name, Thumbnail string
	BirthDate           *time.Time
	Hidden, Favorite    bool
	Color               *string
	UpdatedAt           time.Time
}

// AssetStack 保存原规则可见的主资产与 timeline 子资产数量。
type AssetStack struct {
	ID, PrimaryID string
	Count         int64
}

// AssetTask 保存真实任务账本状态；只有资产 owner 或已获资产访问权的管理员才能读取。
type AssetTask struct {
	Name, Status                               string
	Attempts, Generation                       int32
	QueuedAt, StartedAt, CompletedAt, FailedAt *time.Time
	Error                                      *string
}

// AssetFileSelection 保存服务端选中的路径和媒体属性；RestoreRequired 禁止误发未重建的备份版本。
type AssetFileSelection struct {
	OriginalPath, OriginalName, Type string
	Path                             *string
	RestoreRequired                  bool
	BackupMetadata                   []byte
	ContentOriginal                  bool
}

// MediaFileStat 保存已打开文件的大小及修改时间，供 HTTP Range/条件请求使用。
type MediaFileStat struct {
	Size       int64
	ModifiedAt time.Time
}
