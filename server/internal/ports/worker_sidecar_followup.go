package ports

import (
	"context"
	"encoding/json"
	"time"
)

// WorkerSidecarFollowUpStore 读取原资产类型并独立提交强制元数据派发账本；ctx 取消停止查询，不补偿此前提交。
type WorkerSidecarFollowUpStore interface {
	WorkerSidecarAssetType(ctx context.Context, id string) (*string, error)
	QueueWorkerSidecarMetadata(ctx context.Context, id string, now time.Time) error
	FailWorkerSidecarMetadata(ctx context.Context, id string, cause error) error
}

// WorkerSidecarMetadataJobs 在 ctx 下投递原 metadataExtraction 作业，payload 为原 JSON 对象，保留 Check 扩展字段。
// id 是原稳定 jobId，assetType 只决定新作业的优先级；失败恢复不能改写既有作业选项。
type WorkerSidecarMetadataJobs interface {
	QueueWorkerSidecarMetadataTask(ctx context.Context, id string, payload json.RawMessage, assetType *string) error
}
