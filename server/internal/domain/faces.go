package domain

// FaceBox 保存原图整数框或编辑投影；浮点字段保留零尺寸变换的非有限值，HTTP 按原规则映射为 null。
type FaceBox struct {
	ImageWidth  float64 `json:"imageWidth"`
	ImageHeight float64 `json:"imageHeight"`
	X1          float64 `json:"boundingBoxX1"`
	X2          float64 `json:"boundingBoxX2"`
	Y1          float64 `json:"boundingBoxY1"`
	Y2          float64 `json:"boundingBoxY2"`
}

// Face 是真实 asset_face 记录和当前查看者的可空人物版本，不包含 embedding。
type Face struct {
	ID, AssetID, Source string
	GroupID             *string
	Box                 FaceBox
	Person              *Person
}

// FaceCreate 的坐标基于客户端编辑预览；UserID 虽在源 DTO 中接受，但不改变实际操作 owner。
type FaceCreate struct {
	PersonID, AssetID                            string
	ImageWidth, ImageHeight, X, Y, Width, Height int64
}

// FaceEdit 是已持久化编辑的类型投影；参数字段只参与当前 action，不改写编辑内容。
type FaceEdit struct {
	Action     string             `json:"action"`
	Parameters FaceEditParameters `json:"parameters"`
}

// FaceEditParameters 保存 crop/rotate/mirror 的实际参数，缺省数值与 JSON 读取保持一致。
type FaceEditParameters struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Angle  float64 `json:"angle"`
	Axis   string  `json:"axis"`
}

// FaceFrame 包含原 EXIF 尺寸、当前派生图尺寸及编辑；HasEXIF 区分源 inner-join 失败与零尺寸。
type FaceFrame struct {
	Width, Height                 int64
	OriginalWidth, OriginalHeight int64
	Orientation                   *string
	HasEXIF                       bool
	Edits                         []FaceEdit
}
