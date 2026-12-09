package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerVideoPolicy 是原离线转码完整配置投影；realtime HLS配置不参与这两个处理器的命令生成。
type WorkerVideoPolicy struct {
	CRF                 int      `json:"crf"`
	Threads             int      `json:"threads"`
	Preset              string   `json:"preset"`
	TargetVideoCodec    string   `json:"targetVideoCodec"`
	AcceptedVideoCodecs []string `json:"acceptedVideoCodecs"`
	TargetAudioCodec    string   `json:"targetAudioCodec"`
	AcceptedAudioCodecs []string `json:"acceptedAudioCodecs"`
	AcceptedContainers  []string `json:"acceptedContainers"`
	TargetResolution    string   `json:"targetResolution"`
	MaxBitrate          string   `json:"maxBitrate"`
	BFrames             int      `json:"bframes"`
	Refs                int      `json:"refs"`
	GOPSize             int      `json:"gopSize"`
	TemporalAQ          bool     `json:"temporalAQ"`
	CQMode              string   `json:"cqMode"`
	TwoPass             bool     `json:"twoPass"`
	PreferredHWDevice   string   `json:"preferredHwDevice"`
	Transcode           string   `json:"transcode"`
	Accel               string   `json:"accel"`
	AccelDecode         bool     `json:"accelDecode"`
	Tonemap             string   `json:"tonemap"`
}

// WorkerVideoConfig 保留原单视频withCache:true读取；批量不读取转码设置。
type WorkerVideoConfig interface {
	WorkerVideoPolicy(context.Context) (WorkerVideoPolicy, error)
}

// WorkerVideoStream 是原视频元数据投影，数字颜色枚举直接来自数据库，不用ffprobe替换已持久化值。
type WorkerVideoStream struct {
	Index, Width, Height, Rotation, Bitrate, FrameCount int
	ColorPrimaries, ColorTransfer, ColorMatrix          int
	CodecName, PixelFormat                              string
}

// WorkerVideoAudio 缺流通过外层nil表示，codec为空不被擅自当成没有音频。
type WorkerVideoAudio struct {
	Index     int
	CodecName string
}

// WorkerVideoFormat 保留原formatName/LongName映射；duration/bitrate不参与原离线命令生成。
type WorkerVideoFormat struct{ FormatName, FormatLongName string }

// WorkerVideoFile 保留旧编码文件的删除身份，upsert后其他派生图登记不变。
type WorkerVideoFile struct {
	ID, Path, Type string
	IsEdited       bool
}

// WorkerVideoAsset 对应原inner EXIF/VIDEO和left AUDIO快照；显式处理不增加hidden/soft-delete过滤。
type WorkerVideoAsset struct {
	ID, OwnerID, OriginalPath string
	Files                     []WorkerVideoFile
	Video                     *WorkerVideoStream
	Audio                     *WorkerVideoAudio
	Format                    *WorkerVideoFormat
}

// WorkerVideoStore 保留候选流、阶段账本和独立文件登记提交，不在业务里建立新全流程事务。
type WorkerVideoStore interface {
	WorkerVideoAssets(context.Context, bool) iter.Seq2[string, error]
	WorkerVideoAsset(context.Context, string) (*WorkerVideoAsset, error)
	QueueWorkerVideoTasks(context.Context, []string, time.Time) error
	FailWorkerVideoTask(context.Context, string, error) error
	UpsertWorkerVideoFile(context.Context, string, string) error
	DeleteWorkerVideoFile(context.Context, string) error
}

// WorkerVideoJobs 把原默认停用策略放在生产边界；停用时既不入队也不写排队账本。
type WorkerVideoJobs interface {
	WorkerVideoQueueEnabled() bool
	QueueWorkerVideos(context.Context, []string) error
}

// WorkerVideoInterfaces 是AppBootstrap原探测快照；只在启动时读取，不逐资产轮询设备。
type WorkerVideoInterfaces struct {
	DRI  []string
	Mali bool
}

// WorkerVideoProbe 在ctx下读取原/dev/dri及Mali ICD/设备状态，普通缺失返回空能力。
type WorkerVideoProbe interface {
	ProbeWorkerVideoInterfaces(context.Context) (WorkerVideoInterfaces, error)
}

// WorkerVideoCommand 对应原离线TranscodeCommand；TwoPass保留两个真实执行和passlog清理语义。
type WorkerVideoCommand struct {
	InputOptions, OutputOptions []string
	TwoPass                     bool
}

// WorkerVideoTarget 保留原ALL/AUDIO/VIDEO/NONE线值；NONE仍可能执行容器remux。
type WorkerVideoTarget string

const (
	WorkerVideoNone        WorkerVideoTarget = "NONE"
	WorkerVideoAudioTarget WorkerVideoTarget = "AUDIO"
	WorkerVideoVideoTarget WorkerVideoTarget = "VIDEO"
	WorkerVideoAll         WorkerVideoTarget = "ALL"
)

// WorkerVideoRenderer 借用固定ffmpeg/nice路径执行命令，不运行TypeScript业务或自改配置。
type WorkerVideoRenderer interface {
	RenderWorkerVideo(context.Context, string, string, WorkerVideoCommand) error
}
