package domain

import "encoding/json"

// IphonePreparationCounts 是目标库在线、未删除外部资产的数据库统计，包含图片与视频。
type IphonePreparationCounts struct {
	Total   int64 `json:"total"`
	Ready   int64 `json:"ready"`
	Pending int64 `json:"pending"`
}

// IphonePreparationProgress 保留管理员指纹准备状态；Batch 为原生任务进度对象，未创建时为 null。
type IphonePreparationProgress struct {
	Enabled        bool `json:"enabled"`
	UploadsEnabled bool `json:"uploadsEnabled"`
	Continuous     bool `json:"continuous"`
	IphonePreparationCounts
	State string          `json:"state"`
	Batch json.RawMessage `json:"batch"`
}

// IphonePreparationJob 保留原生任务存在性、状态与对象进度，不把数字初始进度误报为批次对象。
type IphonePreparationJob struct {
	Exists bool
	State  string
	Batch  json.RawMessage
}

// IphonePreparationControl 是指定库的接续意图；Limit 必须为 1..5000，缺失时为 5000。
type IphonePreparationControl struct {
	Enabled bool
	Limit   int
}
