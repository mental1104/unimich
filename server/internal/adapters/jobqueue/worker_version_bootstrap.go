package jobqueue

import "context"

// QueueWorkerVersionCheck 在 ctx 下投递原明确 {} 数据；不加自定义去重或延迟，使用原队列默认选项。
func (b *Background) QueueWorkerVersionCheck(ctx context.Context) error {
	_, err := addObserved(ctx, b.queue, "VersionCheck", struct{}{}, nil)
	return err
}

// QueueWorkerMemoryGeneration 在 ctx 下产生升级补建任务；原省略 data 经 BullMQ 规范化为 {}。
// 不立即执行或删除现有记忆，不加自定义 jobId。
func (b *Background) QueueWorkerMemoryGeneration(ctx context.Context) error {
	_, err := addObserved(ctx, b.queue, "MemoryGenerate", struct{}{}, nil)
	return err
}
