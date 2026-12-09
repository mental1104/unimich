package domain

import "encoding/json"

// AssetEdit 是原编辑线协议；Parameters 保留已验证的 action 具体对象，绝不写入原片。
type AssetEdit struct {
	ID         string          `json:"id,omitempty"`
	Action     string          `json:"action"`
	Parameters json.RawMessage `json:"parameters"`
}

// AssetEditState 是 getForEdit 的原 EXIF 内连接投影；未提取尺寸不能用当前缩略图猜测。
type AssetEditState struct {
	Type, OriginalPath, OriginalFileName  string
	MotionID, Orientation, ProjectionType *string
	Width, Height                         int64
}
