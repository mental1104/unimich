package domain

import (
	"encoding/json"
	"time"
)

// PhotoEditAnalysisInput 是实际送给模型的已授权图像和测量；Paths有序为原片、上传版、可选父版。
// Source为实际选图来源；Editor可空，Direction只供生成建议，Note只供上传评价。
type PhotoEditAnalysisInput struct {
	Paths                   []string
	Source, Direction, Note string
	Editor                  *string
	Original, Edited        PhotoEditHistogram
	Parent                  *PhotoEditHistogram
}

// PhotoEditPlanResult 保存已通过实时Schema的建议JSON与可执行参数，不接受模型返回的任意命令。
type PhotoEditPlanResult struct {
	JSON   json.RawMessage
	Render PhotoEditRender
}

// PhotoEditAnalysisReport 是后台任务已验证的结果；Kind选择Plan或Review，Parent允许为空。
type PhotoEditAnalysisReport struct {
	Kind, Source     string
	Original, Edited PhotoEditHistogram
	Parent           *PhotoEditHistogram
	Plan, Review     json.RawMessage
}

// PhotoEditVersion 是独立工作台的持久版本；所有者只供授权和目录定位，不直接公开。
// 源ID和分支关系可在原片删除后继续存在，文件与分析进度由独立端口管理。
type PhotoEditVersion struct {
	ID, OwnerID, AssetID, AssetName  string
	ParentID                         *string
	Kind                             string
	Editor                           *string
	Filename, Extension, Note, State string
	CommittedAt                      *time.Time
	CreatedAt                        time.Time
	Progress                         *PhotoEditProgress
}

// PhotoEditProgress 是API内存中的后台进度快照；不持久化，也不包含模型私有推理。
type PhotoEditProgress struct {
	Stage    string `json:"stage"`
	QueuedAt int64  `json:"queuedAt"`
	Summary  string `json:"summary"`
}

// PhotoEditProject 是当前用户仍可浏览的源资产索引；UpdatedAt为最新版本创建时间。
type PhotoEditProject struct {
	AssetID, AssetName string
	UpdatedAt          time.Time
}

// PhotoEditImageInfo 是原生解码器实际读出的图像属性；格式来自内容，不来自用户扩展名。
// UploadAccepted 保留原单页 JPEG/PNG/WebP/TIFF/HEVC HEIF 判断，其他格式仍可供内部预览使用。
type PhotoEditImageInfo struct {
	Format         string  `json:"format"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	Pages          int     `json:"pages"`
	Compression    *string `json:"compression"`
	UploadAccepted bool    `json:"uploadAccepted"`
}

// PhotoEditHistogram 保存模型实际输入的原五项双精度百分比，不推断照片美学质量。
type PhotoEditHistogram struct {
	DarkPercent         float64 `json:"darkPercent"`
	MiddlePercent       float64 `json:"middlePercent"`
	BrightPercent       float64 `json:"brightPercent"`
	BlackClippedPercent float64 `json:"blackClippedPercent"`
	WhiteClippedPercent float64 `json:"whiteClippedPercent"`
}

// PhotoEditCrop 是原片四边裁去的百分比，模型Schema逐边限制0..30。
type PhotoEditCrop struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Right  float64 `json:"right"`
	Bottom float64 `json:"bottom"`
}

// PhotoEditRegion 保存原片坐标的局部曝光/标注；形状、角色和范围由原模型Schema约束。
type PhotoEditRegion struct {
	Kind     string  `json:"kind"`
	Shape    string  `json:"shape"`
	Target   string  `json:"target"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
	Exposure float64 `json:"exposure"`
}

// PhotoEditRender 是新模型方案实际可应用的参数；Regions保持非nil空列表，不代表旧报告缺失regions。
type PhotoEditRender struct {
	Crop       PhotoEditCrop     `json:"crop"`
	Exposure   float64           `json:"exposure"`
	Warmth     float64           `json:"warmth"`
	Contrast   float64           `json:"contrast"`
	Saturation float64           `json:"saturation"`
	Regions    []PhotoEditRegion `json:"regions"`
}
