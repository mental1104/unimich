package domain

import (
	"encoding/json"
	"time"
)

// AssetMetadata 是资产的独立 JSON 键值，不是 EXIF；AssetID 仅在批量响应公开。
type AssetMetadata struct {
	AssetID   string          `json:"assetId,omitempty"`
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"-"`
}
