package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/whitebalance"
	"iter"
	"time"
)

// WorkerMetadataVideoFormat 是原ffprobe format投影；缺少字符串保留省略，数值parse失败为0。
type WorkerMetadataVideoFormat struct {
	NoMediaStreams bool    `json:"-"`
	FormatName     *string `json:"formatName,omitempty"`
	FormatLongName *string `json:"formatLongName,omitempty"`
	Duration       float64 `json:"duration"`
	Bitrate        float64 `json:"bitrate"`
}

// WorkerMetadataVideoStream 保留主视频流选择后的原持久化字段；可空值不得默默补默认profile/时基。
type WorkerMetadataVideoStream struct {
	Index                     float64  `json:"index"`
	Height                    float64  `json:"height"`
	Width                     float64  `json:"width"`
	CodecName                 *string  `json:"codecName"`
	Profile                   *float64 `json:"profile"`
	Level                     *float64 `json:"level"`
	FrameCount                float64  `json:"frameCount"`
	FrameRate                 *float64 `json:"frameRate"`
	Duration                  *float64 `json:"duration"`
	TimeBase                  *float64 `json:"timeBase"`
	Rotation                  float64  `json:"rotation"`
	Bitrate                   float64  `json:"bitrate"`
	PixelFormat               string   `json:"pixelFormat"`
	ColorPrimaries            float64  `json:"colorPrimaries"`
	ColorMatrix               float64  `json:"colorMatrix"`
	ColorTransfer             float64  `json:"colorTransfer"`
	DvProfile                 *float64 `json:"dvProfile"`
	DvLevel                   *float64 `json:"dvLevel"`
	DvBlSignalCompatibilityID *float64 `json:"dvBlSignalCompatibilityId"`
}

// WorkerMetadataAudioStream 是原非unknown音轨的索引/编码/profile/bitrate，不加载波形或音频内容。
type WorkerMetadataAudioStream struct {
	Index     float64  `json:"index"`
	CodecName *string  `json:"codecName"`
	Profile   *float64 `json:"profile"`
	Bitrate   float64  `json:"bitrate"`
}

// WorkerMetadataVideoInfo 保留原稳定排序后的全部视频/音频流；主流由调用方按第一个元素选择。
type WorkerMetadataVideoInfo struct {
	Format       WorkerMetadataVideoFormat   `json:"format"`
	VideoStreams []WorkerMetadataVideoStream `json:"videoStreams"`
	AudioStreams []WorkerMetadataAudioStream `json:"audioStreams"`
}

// WorkerMetadataPackets 是原丢弃包/关键帧/CFR结果；nil表示没有可用非discard包，而非零长度视频。
type WorkerMetadataPackets struct {
	TotalDuration       float64   `json:"totalDuration"`
	PacketCount         float64   `json:"packetCount"`
	OutputFrames        float64   `json:"outputFrames"`
	KeyframePts         []float64 `json:"keyframePts"`
	KeyframeAccDuration []float64 `json:"keyframeAccDuration"`
	KeyframeOwnDuration []float64 `json:"keyframeOwnDuration"`
}

// WorkerMetadataMediaProbe 在ctx下执行真实ffprobe；countFrames沿原-count_packets，时间/计数不从文件名猜测。
type WorkerMetadataMediaProbe interface {
	ProbeWorkerMetadata(ctx context.Context, path string, countFrames bool) (WorkerMetadataVideoInfo, error)
	ProbeWorkerMetadataPackets(ctx context.Context, path string, index float64, timeBase, duration *float64) (*WorkerMetadataPackets, error)
}

// WorkerMetadataQueueAsset 是原候选流的id/type；不在候选阶段读取原片或使用可见性过滤。
type WorkerMetadataQueueAsset struct{ ID, Type string }

// WorkerMetadataQueueStore 负责候选与原稳定任务账本，ctx取消/提前结束迭代须释放数据库资源。
type WorkerMetadataQueueStore interface {
	WorkerMetadataQueueAssets(ctx context.Context, force bool) iter.Seq2[WorkerMetadataQueueAsset, error]
	QueueWorkerMetadataTasks(ctx context.Context, ids []string, force bool, now time.Time) ([]string, error)
	FailWorkerMetadataTask(ctx context.Context, id string, cause error) error
}

// WorkerMetadataQueueJobs 保留原稳定id/优先级/失败恢复，payload为原线协议对象，不引入业务代理。
type WorkerMetadataQueueJobs interface {
	QueueWorkerMetadataExtraction(ctx context.Context, id string, payload json.RawMessage, assetType string) error
}

// WorkerMetadataRawExif 保存ExifTool原始JSON值和诊断；尚未应用vendored日期/GPS/时区归一化，不能直接当业务标签。
type WorkerMetadataRawExif struct {
	Tags     map[string]json.RawMessage `json:"tags"`
	Stderr   string                     `json:"stderr"`
	ExitCode int                        `json:"exitCode"`
}

// WorkerMetadataRawExifReader 只读原始工具层；日期/时区/geo-tz解析由下一层负责，ctx取消传播而不伪装空标签成功。
type WorkerMetadataRawExifReader interface {
	ReadWorkerMetadataRaw(ctx context.Context, path string, videoExtension bool) (WorkerMetadataRawExif, error)
	ExtractWorkerMetadataBinary(ctx context.Context, path, tag string) ([]byte, error)
}

// WorkerMetadataDate 保存完整EXIF拍摄日期的原值、有效瞬间与时区来源；无区日期以UTC承载墙钟而非宿主机本地区。
type WorkerMetadataDate struct {
	Raw          string
	Value        time.Time
	Zone         string
	HasZone      bool
	InferredZone bool
}

// WorkerMetadataParsedTags 是单资产读取需要的标签及完整日期投影；不把任意标签的字符串日期误作已解析拍摄时间。
type WorkerMetadataParsedTags struct {
	Tags         map[string]any
	Dates        map[string]WorkerMetadataDate
	Zone         string
	ZoneSource   string
	ZoneLocation *time.Location
	Errors       []string
	Warnings     []string
}

// WorkerMetadataReadFile 是读取时的原侧车引用，编辑版不得作为原片侧车合并。
type WorkerMetadataReadFile struct {
	Type, Path string
	IsEdited   bool
}

// WorkerMetadataReadAsset 只承载原片类型与文件引用，不在工具层读取用户、权限或数据库。
type WorkerMetadataReadAsset struct {
	OriginalPath, Type string
	Files              []WorkerMetadataReadFile
}

// WorkerMetadataReadResult 是原getExifTags合并后的标签和可选主流/包；缺少probe时Format保持nil。
type WorkerMetadataReadResult struct {
	WhiteBalance     *whitebalance.Info `json:"-"`
	CaptureSnapshot  []byte             `json:"-"`
	WhiteBalanceRead bool               `json:"-"`
	Parsed           WorkerMetadataParsedTags
	Audio            *WorkerMetadataAudioStream
	Video            *WorkerMetadataVideoStream
	Packets          *WorkerMetadataPackets
	Format           *WorkerMetadataVideoFormat
}

// WorkerMetadataReader 在ctx下完成并行原片/侧车/视频读取及原优先级合并，不负责持久化。
type WorkerMetadataReader interface {
	ReadWorkerMetadata(ctx context.Context, asset WorkerMetadataReadAsset) (WorkerMetadataReadResult, error)
}

// WorkerMetadataAsset 是单资产提取所需的原数据库快照；BackupChecksum存在即走引用原片恢复，不改数据库原片路径。
type WorkerMetadataAsset struct {
	CaptureRevision    string `json:"-"`
	WhiteBalanceSource string `json:"-"`
	NoMediaStreams     bool   `json:"-"`
	// ContentVersion 仅为本任务恢复路径标识，文件时间仍用逻辑资产时间，不写入数据库。
	ContentVersion                                                    bool
	ID, OwnerID, ClusterGroupID, Type, OriginalPath, OriginalFileName string
	FileCreatedAt, LocalDateTime, FileModifiedAt                      time.Time
	Width, Height                                                     *int32
	IsEdited, IsExternal, IsRaw                                       bool
	LibraryID, LivePhotoVideoID                                       *string
	BackupChecksum, BackupMetadata                                    []byte
	Files                                                             []WorkerMetadataReadFile
	Faces                                                             json.RawMessage
}

// WorkerMetadataFileStat 保留原stat的大小、mtime与可用birthtime；BirthTime零值等价Linux未提供出生时间。
type WorkerMetadataFileStat struct {
	Size                  int64
	ModifiedAt, BirthTime time.Time
}

// WorkerMetadataDates 保存绝对拍摄时间与UTC承载的本地墙钟，缺少时区用nil而不是空字符串。
type WorkerMetadataDates struct {
	DateTimeOriginal, LocalDateTime time.Time
	TimeZone                        *string
}

// WorkerMetadataSavedDate 保留显式日期编辑和补位前的拍摄时间。补位不能通过新增 GPS 推断时区。
type WorkerMetadataSavedDate struct {
	GeoFill          bool
	DateTimeOriginal *time.Time
	TimeZone         *string
}

// WorkerMetadataAssetUpdate 明确尺寸省略与清空；编辑资产已有尺寸不得被原片重新覆盖。
type WorkerMetadataAssetUpdate struct {
	// 比较原始微秒精度快照，不能在解析期间覆盖用户对拍摄时间的编辑。
	PreviousCreated, PreviousLocal time.Time
	KeepCapture                    bool
	ID                             string
	Dates                          WorkerMetadataDates
	ModifiedAt                     time.Time
	Duration                       *float64
	Width, Height                  *float64
	SetWidth, SetHeight            bool
}

// WorkerMetadataWriteStore 保存原独立提交顺序；EXIF/流/关键帧为单条CTE，标签关联另行事务，不伪造整体回滚。
type WorkerMetadataWriteStore interface {
	QueueWorkerMetadataTasks(context.Context, []string, bool, time.Time) ([]string, error)
	FailWorkerMetadataTask(context.Context, string, error) error
	WorkerMetadataAsset(context.Context, string) (*WorkerMetadataAsset, error)
	WorkerMetadataOriginal(context.Context, string) (string, []byte, error)
	WorkerMetadataSavedDate(context.Context, string) (*WorkerMetadataSavedDate, error)
	SaveWorkerMetadataAsset(context.Context, WorkerMetadataAssetUpdate) error
	SaveWorkerMetadataExif(context.Context, json.RawMessage, json.RawMessage, json.RawMessage, json.RawMessage) error
	WorkerMetadataTagList(context.Context, string) ([]string, error)
	ReplaceWorkerMetadataTags(context.Context, string, []string) error
	SkipWorkerMetadataTask(context.Context, string, time.Time) error
	SaveWorkerMetadataLegacyCompletion(context.Context, string, time.Time) error
	CompleteWorkerMetadataTask(context.Context, string, time.Time, string, []byte) error
}

// WorkerMetadataFiles 对选中原片只读stat、恢复专属临时文件；返回cleanup只允许回收本次恢复文件。
type WorkerMetadataFiles interface {
	StatWorkerMetadataFile(context.Context, string) (WorkerMetadataFileStat, error)
	RestoreWorkerMetadataOriginal(context.Context, string, []byte) (string, func() error, error)
}

// WorkerMetadataPolicy 只投影原配置开关，不在迁移模块再维护默认值。
type WorkerMetadataPolicy struct{ FacesImport, ReverseGeocoding bool }

// WorkerMetadataConfig 在ctx下读取cached指定的共享配置，错误不得伪装关闭功能。
type WorkerMetadataConfig interface {
	WorkerMetadataPolicy(context.Context, bool) (WorkerMetadataPolicy, error)
}

// WorkerMetadataFaceImporter 在ctx下导入原EXIF人物分支；实现保留原人物/缩略图/人脸提交顺序。
type WorkerMetadataFaceImporter interface {
	Apply(context.Context, WorkerMetadataFaceAsset, json.RawMessage) error
}

// WorkerMetadataMotionImporter 在ctx下执行原motion重分支；其内部原有宽catch不得升级为整个提取失败。
type WorkerMetadataMotionImporter interface {
	ApplyWorkerMetadataMotion(context.Context, WorkerMetadataAsset, map[string]any, WorkerMetadataDates, WorkerMetadataFileStat) error
}

// WorkerMetadataExtractedEvents 覆盖AssetMetadataExtracted全部原监听者，而非只派发工作流。
type WorkerMetadataExtractedEvents interface {
	WorkerMetadataExtracted(context.Context, WorkerMetadataAsset, json.RawMessage) error
}

// WorkerMetadataLiveLinker 在ctx下按原CID链接照片/视频，移除隐藏视频相册关系并发送原AssetHide事件。
type WorkerMetadataLiveLinker interface {
	LinkWorkerMetadataLive(context.Context, WorkerMetadataAsset, string) error
}

// WorkerMetadataGeocoder 复用原Geodata.Reverse，无城市时返回三个null字段，不自行调用网络地理服务。
type WorkerMetadataGeocoder interface {
	Reverse(context.Context, float64, float64) ([]domain.GeodataLocation, error)
}
