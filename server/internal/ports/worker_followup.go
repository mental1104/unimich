package ports

import (
	"context"
	"encoding/json"

	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerFollowUpAsset 保留就绪消息需要的原资产及stackId；不额外加载stack关系或推断当前分组。
type WorkerFollowUpAsset struct {
	Asset   domain.AssetDetail
	StackID *string
}

// WorkerFollowUpUpload 是原getByIdsWithAllRelationsButStacks的单SQL快照，人物版本按资产owner加载。
type WorkerFollowUpUpload struct {
	View    WorkerMetadataNotificationAsset
	StackID *string
}

// WorkerFollowUpStore 承担就绪消息和派发账本；ctx取消传播，各方法仍保持独立提交。
type WorkerFollowUpStore interface {
	WorkerFollowUpAsset(context.Context, string) (*WorkerFollowUpAsset, error)
	WorkerFollowUpUpload(context.Context, string) (*WorkerFollowUpUpload, error)
	WorkerFollowUpEdits(context.Context, string) (json.RawMessage, error)
	QueueWorkerFollowUpTasks(context.Context, string, []string) error
	FailWorkerFollowUpTasks(context.Context, string, []string, error) error
}

// WorkerFollowUpJobs 只提交原onDone六种下游任务，保留完整Data和默认重试，不增加去重键。
type WorkerFollowUpJobs interface {
	QueueWorkerFollowUps(context.Context, []QueuedJob) error
}

// WorkerFollowUpEvents 向owner发布指定的原事件与完整JSON负载；返回的传输错误遵循clientSend诊断语义。
type WorkerFollowUpEvents interface {
	SendWorkerFollowUp(context.Context, string, string, json.RawMessage) error
}
