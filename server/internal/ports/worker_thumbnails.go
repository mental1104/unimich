package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/histogram"
	"iter"
	"time"
)

// WorkerThumbnailsPolicy 是批量任务当前需要的完整配置投影；后续渲染设置由同一共享配置继续提供。
type WorkerThumbnailsPolicy struct{ FullsizeEnabled bool }

// WorkerThumbnailsConfig 保留原批量withCache:true读取，配置失败不能伪装成无候选。
type WorkerThumbnailsConfig interface {
	WorkerThumbnailsPolicy(context.Context) (WorkerThumbnailsPolicy, error)
}

// WorkerThumbnailCandidate 是原资产候选；isEdited决定普通与编辑两个任务的分流。
type WorkerThumbnailCandidate struct {
	ID       string
	IsEdited bool
}

// WorkerThumbnailPerson 是原人物流快照，不排除隐藏人物，FaceAssetID nil时需补随机有效脸。
type WorkerThumbnailPerson struct {
	OwnerID, PersonGroupID string
	FaceAssetID            *string
}

// WorkerThumbnailJobName 限制本批生产的原三个名字，不接受任意队列目标。
type WorkerThumbnailJobName string

const (
	WorkerThumbnailAsset     WorkerThumbnailJobName = "AssetGenerateThumbnails"
	WorkerThumbnailEdited    WorkerThumbnailJobName = "AssetEditThumbnailGeneration"
	WorkerThumbnailPersonJob WorkerThumbnailJobName = "PersonGenerateThumbnail"
)

// WorkerThumbnailDispatch 携带原任务名和资产或人物身份；生产端按Name选择固定payload，不输出空的无关字段。
type WorkerThumbnailDispatch struct {
	Name                       WorkerThumbnailJobName
	ID, OwnerID, PersonGroupID string
}

// WorkerThumbnailsStore 保存原流筛选、人物补脸和普通缩略图阶段账本；不在批量任务读取媒体文件。
type WorkerThumbnailsStore interface {
	WorkerThumbnailAssets(context.Context, bool, bool) iter.Seq2[WorkerThumbnailCandidate, error]
	WorkerThumbnailPeople(context.Context, bool) iter.Seq2[WorkerThumbnailPerson, error]
	WorkerThumbnailRandomFace(context.Context, string) (*string, error)
	SetWorkerThumbnailPersonFace(context.Context, string, string, string) error
	QueueWorkerThumbnailTasks(context.Context, []string, time.Time) error
	FailWorkerThumbnailTask(context.Context, string, error) error
}

// WorkerThumbnailsJobs 以原批次派发普通/编辑/人物任务，保留queueAll分组，不接受未实现名字。
type WorkerThumbnailsJobs interface {
	QueueWorkerThumbnails(context.Context, []WorkerThumbnailDispatch) error
}

// WorkerThumbnailEncoding 是原preview/thumbnail/fullsize配置；Size=0只用于没有resize的fullsize。
type WorkerThumbnailEncoding struct {
	Format        string
	Size, Quality int
	Progressive   bool
}

// WorkerThumbnailImagePolicy 读取原完整image设置，不从任务payload接受额外工具或ICC路径。
type WorkerThumbnailImagePolicy struct {
	Colorspace                       string
	ExtractEmbedded, FullsizeEnabled bool
	Preview, Thumbnail, Fullsize     WorkerThumbnailEncoding
}

// WorkerThumbnailImageConfig 在ctx下使用原withCache:true的共享配置。
type WorkerThumbnailImageConfig interface {
	WorkerThumbnailImagePolicy(context.Context) (WorkerThumbnailImagePolicy, error)
}

// WorkerPersonThumbnailData 是原人物缩略图快照，不额外过滤资产visibility或已删除状态。
type WorkerPersonThumbnailData struct {
	X1, Y1, X2, Y2, OldWidth, OldHeight float64
	Type, OriginalPath                  string
	ExifOrientation, PreviewPath        *string
}

// WorkerPersonThumbnailStore 只承担原查询和最终人物路径独立提交；实际裁剪不回写人脸框。
type WorkerPersonThumbnailStore interface {
	WorkerPersonThumbnailData(context.Context, string, string) (*WorkerPersonThumbnailData, error)
	SaveWorkerPersonThumbnail(context.Context, string, string, string) error
}

// WorkerThumbnailImageInfo 来自真实解码器，IsTransparent保留原metadata.hasAlpha语义而非逐像素透明检查。
type WorkerThumbnailImageInfo struct {
	Width, Height, Channels int
	IsTransparent           bool
}

// WorkerThumbnailPixels 拥有一次解码的任务临时raw文件；Release必须在所有读取完成后调用，重复安全。
type WorkerThumbnailPixels struct {
	Histogram               *histogram.Result
	Path                    string
	Width, Height, Channels int
	Premultiplied           bool
	Release                 func() error
}

// WorkerThumbnailExtract 拥有ExifTool首次成功提取的JPEG/JXL临时文件，Release只回收本次文件。
type WorkerThumbnailExtract struct {
	Path, Format string
	Release      func() error
}

// WorkerThumbnailDecodeOptions 是原真实decodeImage参数；Orientation仅在内嵌图缺EXIF方向时传入。
type WorkerThumbnailDecodeOptions struct {
	HistogramSource      string
	Colorspace           string
	ProcessInvalidImages bool
	Orientation          *string
	Size                 int
}

// WorkerThumbnailRenderOptions 保留原编辑数组和解码层级；不引入成片工作台的受限参数Schema。
type WorkerThumbnailRenderOptions struct {
	Colorspace                  string
	Format                      string
	Size, Quality, DecodingTier int
	Progressive                 bool
	Edits                       []domain.FaceEdit
}

// WorkerThumbnailRenderer 使用真实libvips/ExifTool，输入只读、输出由任务派生路径明确指定，不调用TS业务。
type WorkerThumbnailRenderer interface {
	ExtractWorkerThumbnail(context.Context, string) (*WorkerThumbnailExtract, error)
	InspectWorkerThumbnail(context.Context, string) (WorkerThumbnailImageInfo, error)
	DecodeWorkerThumbnail(context.Context, string, WorkerThumbnailDecodeOptions) (WorkerThumbnailPixels, error)
	RenderWorkerThumbnail(context.Context, WorkerThumbnailPixels, WorkerThumbnailRenderOptions, string) (WorkerThumbnailImageInfo, error)
	HashWorkerThumbnail(context.Context, WorkerThumbnailPixels, []domain.FaceEdit) ([]byte, error)
	WriteWorkerThumbnailExif(context.Context, string, *string, *string) (bool, error)
	CopyWorkerThumbnailTagGroup(context.Context, string, string, string) (bool, error)
}

// WorkerThumbnailFolders 复用StorageCore原existsSync/mkdirSync语义，仅创建给定输出的父目录。
type WorkerThumbnailFolders interface {
	EnsureWorkerFolders(context.Context, string) error
}
