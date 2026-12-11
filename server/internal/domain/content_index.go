package domain

import "encoding/json"

// ContentIndexRange 固定一次回填的 UUID 范围；Sample 不能封存，Seal 只用于完整覆盖后的自动开门。
type ContentIndexRange struct {
	After, Through string
	Sample, Seal   bool
}

// ContentInventoryOrder 只保存排序快照的资产身份与类型，不携带路径、EXIF 或恢复配方。
// 顺序由存储层固定为照片、视频、其他类型，各类拍摄时间倒序并用 ID 打破并列。
type ContentInventoryOrder struct {
	ID, Type string
}

// ContentIndexCounts 描述实际数据库覆盖，失败和离线不能当作已完成；不携带路径或 EXIF。
type ContentIndexCounts struct {
	Media    map[string]ContentMediaCoverage `json:"media,omitempty"`
	Total    int64                           `json:"total"`
	Ready    int64                           `json:"ready"`
	Failed   int64                           `json:"failed"`
	Pending  int64                           `json:"pending"`
	Offline  int64                           `json:"offline"`
	Sealed   bool                            `json:"sealed"`
	Failures []ContentIndexFailure           `json:"failures"`
}

// ContentIndexFailure 仅向管理员定位未通过的资产和通用失败码，不返回来源路径、指纹或 EXIF。
type ContentIndexFailure struct {
	AssetID string `json:"assetId"`
	Code    string `json:"code"`
}

// ContentIndexJob 是管理员可见的有界作业摘要；Progress 来自持久化检查点，错误仅使用通用码。
type ContentIndexJob struct {
	ID         string          `json:"id"`
	Phase      string          `json:"phase"`
	State      string          `json:"state"`
	Progress   json.RawMessage `json:"progress"`
	Failure    string          `json:"failure,omitempty"`
	Attempts   int64           `json:"attempts"`
	QueuedAt   int64           `json:"queuedAt"`
	StartedAt  int64           `json:"startedAt"`
	FinishedAt int64           `json:"finishedAt"`
}

// ContentIndexQueueState 保留 BullMQ 状态和最近运行身份，父任务等待依赖不会显示成完成。
type ContentIndexQueueState struct {
	WorkerOnline bool              `json:"workerOnline"`
	Paused       bool              `json:"paused"`
	RunID        string            `json:"runId"`
	Counts       map[string]int64  `json:"counts"`
	Jobs         []ContentIndexJob `json:"jobs"`
}

// ContentIndexProgress 合并队列与覆盖状态；GateRequested 只表示配置意图，Ready 才表示可用。
type ContentIndexProgress struct {
	ContentIndexCounts
	Queue         ContentIndexQueueState `json:"queue"`
	GateRequested bool                   `json:"gateRequested"`
	GateReady     bool                   `json:"gateReady"`
}

// ContentMediaCoverage 独立展示一类有效媒体的覆盖，不用全库sealed代替类型就绪。
type ContentMediaCoverage struct {
	Total    int64 `json:"total"`
	Ready    int64 `json:"ready"`
	Pending  int64 `json:"pending"`
	Verified bool  `json:"verified"`
}
