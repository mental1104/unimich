package jobqueue

import "context"

// PauseLocal 在ctx下只停止本实例取新任务，不修改全局持久化暂停；在途继续续锁并自然结束。
func (c *Consumer) PauseLocal(ctx context.Context) error { return c.worker.Pause(ctx, true) }

// ResumeLocal 恢复本实例取任务，不恢复管理员持久化暂停；ctx取消时不改变当前状态。
func (c *Consumer) ResumeLocal(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.worker.Resume()
	return nil
}

// LocalPaused 返回本实例的原子暂停状态，不访问Redis或推断全局暂停。
func (c *Consumer) LocalPaused() bool { return c.worker.IsPaused() }
