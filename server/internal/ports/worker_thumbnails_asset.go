package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerThumbnailFile 保留原文件身份及同步比较字段，空ID只用于新生成的待upsert文件。
type WorkerThumbnailFile struct {
	ID, AssetID, Type, Path                string
	IsEdited, IsProgressive, IsTransparent bool
}

// WorkerThumbnailExif 是原inner join EXIF中实际参与颜色、全尺寸、方向和可见性判断的字段。
type WorkerThumbnailExif struct {
	Width, Height                                               float64
	Orientation, Colorspace, ProfileDescription, ProjectionType *string
	BitsPerSample                                               *int
}

// WorkerThumbnailVideo 保留原数字枚举；没有video行时整个对象为nil，不用零值伪造元数据。
type WorkerThumbnailVideo struct {
	Width, Height, Rotation                           int
	Index, ColorPrimaries, ColorMatrix, ColorTransfer int
	CodecName, FormatName, PixelFormat                string
}

// WorkerThumbnailAsset 固定本次业务快照，不过滤soft delete，BackupChecksum区分NULL与非NULL空bytea。
type WorkerThumbnailAssetData struct {
	CaptureRevision                                               string
	ID, OwnerID, Type, Visibility, OriginalPath, OriginalFileName string
	BackupChecksum, Thumbhash                                     []byte
	Files                                                         []WorkerThumbnailFile
	Edits                                                         []domain.FaceEdit
	Exif                                                          WorkerThumbnailExif
	Video                                                         *WorkerThumbnailVideo
}

// WorkerThumbnailFace 和OCR保留源可见状态与坐标，编辑只改变isVisible而不变更框和身份。
type WorkerThumbnailFace struct {
	ID                            string
	IsVisible                     bool
	X1, Y1, X2, Y2, Width, Height float64
}

// WorkerThumbnailOCR 的坐标是原归一化四边形，text用于复用原Unicode搜索分词。
type WorkerThumbnailOCR struct {
	ID, Text                       string
	IsVisible                      bool
	X1, Y1, X2, Y2, X3, Y3, X4, Y4 float64
}

// WorkerThumbnailAssetStore 保持原独立提交边界，脸与OCR更新各自有事务，文件/哈希/尺寸不合并事务。
type WorkerThumbnailAssetStore interface {
	WorkerThumbnailAsset(context.Context, string) (*WorkerThumbnailAssetData, error)
	WorkerThumbnailOriginal(context.Context, string) (string, []byte, error)
	WorkerThumbnailFaces(context.Context, string) ([]WorkerThumbnailFace, error)
	WorkerThumbnailOCR(context.Context, string) ([]WorkerThumbnailOCR, error)
	SetWorkerThumbnailFaces(context.Context, []string, []string) error
	SetWorkerThumbnailOCR(context.Context, string, []string, []string, string) error
	UpsertWorkerThumbnailFiles(context.Context, []WorkerThumbnailFile) error
	DeleteWorkerThumbnailFiles(context.Context, []string) error
	SaveWorkerThumbnailHash(context.Context, string, []byte) error
	SaveWorkerThumbnailDimensions(context.Context, string, float64, float64) error
}

// WorkerThumbnailOriginalFiles 只恢复此任务所属逻辑原片，并回收恢复文件；复制提取图保留原覆盖写入语义。
type WorkerThumbnailOriginalFiles interface {
	RecoverWorkerThumbnailOriginal(context.Context, string, []byte) (string, func() error, error)
	CopyWorkerThumbnailFile(context.Context, string, string) error
}

// WorkerThumbnailVideoConfig 只投影ThumbnailConfig实际使用的tonemap，硬件编码配置不参与原缩略图分支。
type WorkerThumbnailVideoConfig interface {
	WorkerThumbnailTonemap(context.Context) (string, error)
}

// WorkerThumbnailVideoRenderer 使用真实ffmpeg，只输出一个缩略图，不执行视频转码业务或TS代理。
type WorkerThumbnailVideoRenderer interface {
	RenderWorkerThumbnailVideo(context.Context, string, string, WorkerThumbnailVideo, int, string) error
}
