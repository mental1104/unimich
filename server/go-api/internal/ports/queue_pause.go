package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// QueuePauseController 通过原数据库锁协调暂停意图和原生队列状态；不接管或生成资产任务。
type QueuePauseController interface {
	// PipelinePolicy 在 ctx 下读取原配置和照片链路实际状态，不修改过期或损坏意图。
	PipelinePolicy(context.Context) (domain.PipelinePolicy, error)
	// PauseQueue 在 ctx 下先持久化 name 意图再暂停；temporary 仅在开关启用且属于照片链路时设置期限。
	PauseQueue(ctx context.Context, name string, temporary bool) error
	// ResumeQueue 在 ctx 下先恢复 name 队列再删除意图；失败时保留意图供以后恢复。
	ResumeQueue(ctx context.Context, name string) error
}
