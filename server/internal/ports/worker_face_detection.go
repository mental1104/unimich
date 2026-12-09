package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerFaceDetectionPolicy 是共享 ML/人脸开关及原模型参数的只读投影。
type WorkerFaceDetectionPolicy struct {
	Enabled   bool
	ModelName string
	MinScore  float64
}

// WorkerFaceDetectionConfig 保留批量刷新/单项缓存语义，不另持配置。
type WorkerFaceDetectionConfig interface {
	WorkerFaceDetectionPolicy(context.Context, bool) (WorkerFaceDetectionPolicy, error)
}

// WorkerDetectedFaceBox 保留模型和数据库原坐标，不预先取整或裁剪。
type WorkerDetectedFaceBox struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// WorkerDetectedFace 是模型的一张脸及向量文本；Score 不参与原服务匹配。
type WorkerDetectedFace struct {
	BoundingBox WorkerDetectedFaceBox `json:"boundingBox"`
	Embedding   string                `json:"embedding"`
}

// WorkerDetectedFaces 是原 detectFaces 的响应，尺寸参与归一化 IoU。
type WorkerDetectedFaces struct {
	ImageHeight, ImageWidth float64
	Faces                   []WorkerDetectedFace
}

// WorkerExistingDetectionFace 读取全部旧脸，包括 hidden/deleted 和人工来源；GroupID nil 表示未归属。
type WorkerExistingDetectionFace struct {
	ID, SourceType                                                                      string
	PersonGroupID                                                                       *string
	ImageWidth, ImageHeight, BoundingBoxX1, BoundingBoxY1, BoundingBoxX2, BoundingBoxY2 float64
}

// WorkerFaceDetectionAsset 是原 EXIF 内连接快照；nil Preview 表示没有预览，不读取EXIF内容。
type WorkerFaceDetectionAsset struct {
	ID, Visibility string
	Preview        *string
	Faces          []WorkerExistingDetectionFace
}

// WorkerDetectionFaceInsert 是待创建脸；sourceType/owner/visibility 由原默认值和触发器维护。
type WorkerDetectionFaceInsert struct {
	ID            string  `json:"id"`
	AssetID       string  `json:"assetId"`
	ImageHeight   float64 `json:"imageHeight"`
	ImageWidth    float64 `json:"imageWidth"`
	BoundingBoxX1 float64 `json:"boundingBoxX1"`
	BoundingBoxY1 float64 `json:"boundingBoxY1"`
	BoundingBoxX2 float64 `json:"boundingBoxX2"`
	BoundingBoxY2 float64 `json:"boundingBoxY2"`
}

// WorkerDetectionEmbedding 对应原 face_search 插入；不得改为 ON CONFLICT 更新。
type WorkerDetectionEmbedding struct {
	FaceID    string `json:"faceId"`
	Embedding string `json:"embedding"`
}

// WorkerFaceDetectionStore 保留流式筛选、强制清理、单语句 refresh 和独立阶段提交。
type WorkerFaceDetectionStore interface {
	WorkerFaceDetectionAssets(context.Context, bool) iter.Seq2[string, error]
	WorkerFaceDetectionAsset(context.Context, string) (*WorkerFaceDetectionAsset, error)
	DeleteWorkerMachineLearningFaces(context.Context) error
	VacuumWorkerFaceDetection(context.Context) error
	RefreshWorkerDetectedFaces(context.Context, []WorkerDetectionFaceInsert, []string, []WorkerDetectionEmbedding) error
	MarkWorkerFacesDetected(context.Context, string, time.Time) error
	QueueWorkerFaceDetectionTasks(context.Context, []string, time.Time) error
	FailWorkerFaceDetectionTask(context.Context, string, error) error
}

// WorkerFaceDetectionJobs 分离检测与识别队列；recognizeAll=true 时在单张识别前追加原 force:false 全库任务。
type WorkerFaceDetectionJobs interface {
	QueueWorkerFaceDetection(context.Context, []string) error
	QueueWorkerFaceRecognition(context.Context, bool, []string) error
	QueueWorkerFacePersonCleanup(context.Context) error
}

// WorkerFaceDetectionEncoder 在 ctx 下使用预览文件执行模型外部协议，返回原尺寸和检测脸。
type WorkerFaceDetectionEncoder interface {
	DetectWorkerFaces(context.Context, string, WorkerFaceDetectionPolicy) (WorkerDetectedFaces, error)
}
