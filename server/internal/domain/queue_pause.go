package domain

// QueuePause 是原 Fork 哈希中的暂停意图；Unix 毫秒为持久化期限，nil ResumeAt 表示无限期维护。
type QueuePause struct {
	Mode     string `json:"mode"`
	PausedAt int64  `json:"pausedAt"`
	ResumeAt *int64 `json:"resumeAt"`
}

// PipelineQueuePolicy 投影真实 BullMQ 暂停标记与独立 Fork 意图，nil Pause 必须输出 null。
type PipelineQueuePolicy struct {
	Name     string      `json:"name"`
	IsPaused bool        `json:"isPaused"`
	Pause    *QueuePause `json:"pause"`
}

// PipelinePolicy 按原照片队列顺序返回当前配置及状态，不触发扫描或补跑。
type PipelinePolicy struct {
	Enabled    bool                  `json:"enabled"`
	DurationMs int64                 `json:"durationMs"`
	Queues     []PipelineQueuePolicy `json:"queues"`
}

// PipelineQueues 按原巡检顺序返回照片链路队列；离线转码/迁移/数据库维护不能被自动恢复。
func PipelineQueues() []string {
	return []string{"library", "metadataExtraction", "videoMetadataExtraction", "thumbnailGeneration", "nikonPairing", "sidecar", "smartSearch", "faceDetection", "facialRecognition", "duplicateDetection", "ocr", "editor"}
}

// IsPipelineQueue 检查 name 是否参与照片处理链路；调用方不能用任意队列名扩大自动恢复范围。
func IsPipelineQueue(name string) bool {
	for _, item := range PipelineQueues() {
		if item == name {
			return true
		}
	}
	return false
}
