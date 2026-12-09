package domain

import (
	"io"
	"time"
)

// HLSStream 是已由原 worker 提取的播放列表必需元数据，不在 API 解析原片或伪造分帧。
type HLSStream struct{ Width, Height, Rotation, TimeBase, PacketCount, TotalDuration, OutputFrames int }

// HLSSession 是原 worker 持有的有效租约，API 只读取，不创建或直接删除数据库记录。
type HLSSession struct {
	ID, AssetID string
	ExpiresAt   time.Time
}

// HLSEvent 保留原跨进程请求/结果字段，指针索引区分有效的 0 与未提供。
type HLSEvent struct {
	SessionID    string  `json:"sessionId"`
	AssetID      string  `json:"assetId,omitempty"`
	OwnerID      string  `json:"ownerId,omitempty"`
	VariantIndex *int    `json:"variantIndex,omitempty"`
	SegmentIndex *int    `json:"segmentIndex,omitempty"`
	Preview      *bool   `json:"preview,omitempty"`
	Error        *string `json:"error,omitempty"`
}

// HLSVariant 保留原数组索引及分辨率/编码/带宽，排序播放列表时不能重排会话档位索引。
type HLSVariant struct {
	Resolution int    `json:"resolution"`
	Codec      string `json:"codec"`
	Bitrate    int    `json:"bitrate"`
}

// HLSCodecLevel 是源编解码器 level 选择表，不把 Go 的工具链或底层库版本当作媒体格式。
type HLSCodecLevel struct {
	MaxFrame, MaxRate float64
	Token             string
}

// HLSConstants 由冻结参考模块导出的纯协议常量，API 编译嵌入后独立运行。
type HLSConstants struct {
	Variants                                    []HLSVariant
	H264, HEVC, AV1                             []HLSCodecLevel
	SegmentDuration, PreviewResolution, Version int
}

// HLSFile 是已打开的只读分片，文件流和关闭责任归 HTTP 调用方。
type HLSFile struct {
	Stream io.ReadSeekCloser
	Stat   MediaFileStat
}
