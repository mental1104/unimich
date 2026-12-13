package ports

import (
	"context"
	"encoding/json"
)

// QueuedJob 是队列消费边界的只读任务信封；Data 是原持久化 JSON，不包含库句柄。
// Attempt 从 1 开始，MaxAttempts 保留生产者的有界重试次数；消费者不能改写 payload 或任务 ID。
type QueuedJob struct {
	LibrarySources       []string
	ID, Name, Queue      string
	Data                 json.RawMessage
	Attempt, MaxAttempts int64
}

// JobProcessor 在 ctx 控制下执行任务及应用层生命周期；返回错误交给队列处理重试/失败。
// ctx 在失锁或强制退出时取消；处理器必须配合退出，不应在取消后继续写业务数据。
type JobProcessor func(ctx context.Context, job QueuedJob) error
