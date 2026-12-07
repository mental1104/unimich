package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetTaskStore 写原任务阶段账本；所有方法随 ctx 取消，不执行迁移或伪造完成状态。
type AssetTaskStore interface {
	// AssetTaskTypes 读取 ids 的真实类型，用于 metadata 图片/视频优先级。
	AssetTaskTypes(ctx context.Context, ids []string) (map[string]string, error)
	// QueueAssetTasks 在 ctx 下去重 ids 后更新阶段 task；metadataForce 重置尝试次数并递增既有代次。
	QueueAssetTasks(ctx context.Context, ids []string, task string, metadataForce bool) error
	// FailAssetTasks 为本批 ids/task 记原派发失败，message 不得包含凭据；不覆盖原错误返回。
	FailAssetTasks(ctx context.Context, ids []string, task, message string) error
}

// AssetTaskProducer 向固定原队列生产实际任务，队列句柄由装配层关闭。
type AssetTaskProducer interface {
	// EnqueueAssetTasks 在 ctx 下生产 name 对应的 payloads；调用方保留重复 ID，返回实际投递错误。
	EnqueueAssetTasks(ctx context.Context, name string, payloads []domain.AssetTaskPayload) error
}
