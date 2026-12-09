package domain

import "encoding/json"

// QueueJob 是队列查询的原始公开 DTO；Data 保留 worker 的完整 JSON 负载，不暴露内部连接或重试对象。
type QueueJob struct {
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"`
}

// QueueNames 按原 QueueName 枚举顺序返回全量队列；每次返回独立切片，避免调用者修改全局约束。
func QueueNames() []string {
	return []string{"thumbnailGeneration", "metadataExtraction", "videoMetadataExtraction", "nikonPairing", "videoConversion", "faceDetection", "facialRecognition", "smartSearch", "duplicateDetection", "backgroundTask", "storageTemplateMigration", "migration", "search", "sidecar", "library", "notifications", "backupDatabase", "ocr", "workflow", "integrityCheck", "editor"}
}

// ValidQueueName 检查 name 是否为原协议枚举，防止任意 Redis key 被当作公开队列。
func ValidQueueName(name string) bool {
	for _, item := range QueueNames() {
		if item == name {
			return true
		}
	}
	return false
}
