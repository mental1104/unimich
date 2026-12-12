package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerMetadataNotificationAsset 是原单条SQL加载的资产与关系快照，JSON只承载原嵌套关系的数据库日期文本。
// 不包含owner/stack/tasks，不能用API详情查询的额外关系替代原通知负载。
type WorkerMetadataNotificationAsset struct {
	Asset              domain.AssetDetail
	EXIF, Tags, People json.RawMessage
}

// WorkerMetadataNotificationStore 在ctx下查询原通知关系；缺资产返回nil，owner决定人物版本而非资产访问过滤。
type WorkerMetadataNotificationStore interface {
	WorkerMetadataNotificationAsset(context.Context, string, string) (*WorkerMetadataNotificationAsset, error)
}

// WorkerMetadataNotificationSender 发布原公开资产payload到指定owner房间，连接错误沿原clientSend异步语义处理。
type WorkerMetadataNotificationSender interface {
	SendWorkerMetadataAssetUpdate(context.Context, string, json.RawMessage) error
}

// WorkerMetadataAssetNotifier 是第六个原监听者的完整查询/映射/发布入口，不能通过空回调冒充接管。
type WorkerMetadataAssetNotifier interface {
	WorkerMetadataAssetUpdated(context.Context, string, string) error
}

// WorkerMetadataReferenceCandidate 是原iPhone匹配准入查询投影，不携带原片路径或内容指纹。
type WorkerMetadataReferenceCandidate struct {
	ID, UpdateID string
	HasEmbedding bool
}

// WorkerMetadataEventStore 提供原六监听者的额外SQL；ctx控制取消，不在查询时读取文件或扩展候选范围。
type WorkerMetadataEventStore interface {
	MarkEmptyMedia(context.Context, string) error
	WorkerMetadataStackableImage(context.Context, string) (bool, error)
	WorkerMetadataReferenceCandidate(context.Context, string, string, string, string) (*WorkerMetadataReferenceCandidate, error)
	QueueWorkerMetadataEventTask(context.Context, string, string) error
	FailWorkerMetadataEventTask(context.Context, string, string, error) error
}

// WorkerMetadataEventJobs 仅生产元数据事件原有作业；source缺失与显式null的区别必须保留。
type WorkerMetadataEventJobs interface {
	QueueWorkerMetadataRawPair(context.Context, string, string) error
	QueueWorkerMetadataThumbnail(context.Context, string, json.RawMessage) error
	QueueWorkerMetadataTemplate(context.Context, string, json.RawMessage) error
}

// WorkerMetadataReferenceJobs 拥有单个iPhone引用队列生产端，保持400预算和既有完成版本的有界重放。
type WorkerMetadataReferenceJobs interface {
	WorkerMetadataReferenceGeneration(context.Context) (float64, error)
	QueueWorkerMetadataReference(context.Context, WorkerMetadataReferenceCandidate, float64) error
}
