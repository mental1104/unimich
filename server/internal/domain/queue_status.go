package domain

// QueueStatistics 保留原六种计数；paused 是兼容旧队列的字段，不能与 waiting 直接相加推算唯一任务数。
type QueueStatistics struct {
	Active    int64 `json:"active"`
	Completed int64 `json:"completed"`
	Failed    int64 `json:"failed"`
	Delayed   int64 `json:"delayed"`
	Waiting   int64 `json:"waiting"`
	Paused    int64 `json:"paused"`
}

// PipelineStage 表示一个处理节点的全局资产或人脸数量；零值仍输出完整字段以保持管理页契约。
type PipelineStage struct {
	Assigned   *int64 `json:"assigned,omitempty"`
	Skipped    int64  `json:"skipped,omitempty"`
	Total      int64  `json:"total"`
	Completed  int64  `json:"completed"`
	Blocked    int64  `json:"blocked"`
	Failed     int64  `json:"failed"`
	Queued     int64  `json:"queued"`
	Running    int64  `json:"running"`
	NotStarted int64  `json:"notStarted"`
	Unit       string `json:"unit"`
}

// MetadataProgress 统计未软删除且非 hidden 的资产，兼容新任务账本和旧 metadataExtractedAt；Pipeline 还包含待导入路径。
type MetadataProgress struct {
	Total      int64                    `json:"total"`
	Completed  int64                    `json:"completed"`
	Queued     int64                    `json:"queued"`
	Running    int64                    `json:"running"`
	Failed     int64                    `json:"failed"`
	Skipped    int64                    `json:"skipped"`
	NotStarted int64                    `json:"notStarted"`
	Pipeline   map[string]PipelineStage `json:"pipeline"`
}

// ExternalHashProgress 按未软删除且有 libraryId 的资产统计内容指纹，索引值是否存在决定 Indexed。
type ExternalHashProgress struct {
	Total   int64 `json:"total"`
	Indexed int64 `json:"indexed"`
}

// LibraryImportPath 代表扫描器发现的一个图库/路径组合；相同路径属于不同图库时必须分别统计。
type LibraryImportPath struct {
	LibraryID string
	Path      string
}

// QueueStatus 是现代队列 DTO，只有元数据队列和启用指纹索引的图库队列附带数据库进度。
type QueueStatus struct {
	Name                        string                `json:"name"`
	IsPaused                    bool                  `json:"isPaused"`
	Statistics                  QueueStatistics       `json:"statistics"`
	MetadataProgress            *MetadataProgress     `json:"metadataProgress,omitempty"`
	ExternalContentHashProgress *ExternalHashProgress `json:"externalContentHashProgress,omitempty"`
}

// QueueLegacyFlags 表示旧管理入口的活动和暂停状态；活动严格按 active 计数大于零判断。
type QueueLegacyFlags struct {
	IsActive bool `json:"isActive"`
	IsPaused bool `json:"isPaused"`
}

// QueueLegacyStatus 保留旧 /jobs 返回字段，不在旧响应中附加现代流水线统计。
type QueueLegacyStatus struct {
	QueueStatus QueueLegacyFlags `json:"queueStatus"`
	JobCounts   QueueStatistics  `json:"jobCounts"`
}
