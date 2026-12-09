package jobqueue

import (
	"context"
	"log/slog"
)

// WorkerConcurrency 只映射当前角色实际拥有的消费者；构造复制映射，不运行时注册或创建额外队列。
type WorkerConcurrency struct{ consumers map[string]*Consumer }

// NewWorkerConcurrency 借用 consumers 中的非 nil 消费者；关闭权仍归角色，调用者后续修改原 map 不影响此实例。
func NewWorkerConcurrency(consumers map[string]*Consumer) *WorkerConcurrency {
	owned := make(map[string]*Consumer, len(consumers))
	for name, consumer := range consumers {
		owned[name] = consumer
	}
	return &WorkerConcurrency{owned}
}

// SetWorkerQueueConcurrency 在 ctx 下沿原 JobRepository 语义忽略禁用队列，并为未装配队列记录诊断。
// 已存在消费者直接更新原生执行槽；降低限制等待在途任务自然完成，不重启或全局暂停/清空队列。
func (s *WorkerConcurrency) SetWorkerQueueConcurrency(ctx context.Context, queue string, concurrency int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch queue {
	case "videoConversion", "storageTemplateMigration", "migration":
		return nil
	}
	consumer := s.consumers[queue]
	if consumer == nil {
		slog.Warn("Unable to set queue concurrency, worker not found", "queue", queue)
		return nil
	}
	return consumer.SetConcurrency(ctx, concurrency)
}

// SetConcurrency 在 ctx 有效时修改当前消费者的处理并发，保留原生 BullMQ 动态扩缩容/唤醒逻辑。
// 不修改 Redis 全局并发、队列暂停或任务选项，不重新分配消费者连接池。
func (c *Consumer) SetConcurrency(ctx context.Context, concurrency int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.worker.SetConcurrency(concurrency)
}
