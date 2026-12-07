package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PipelinePolicy 在 ctx 下读取真实照片链路策略，不启动任务或改变暂停记录。
func (s *ManualJobs) PipelinePolicy(ctx context.Context) (domain.PipelinePolicy, error) {
	return s.pauses.PipelinePolicy(ctx)
}

// PipelineCommand 在 ctx 下执行已校验的 mode；只允许照片链路，写入顺序和 853 锁复用原队列暂停适配器。
// 执行后读取完整策略；读取失败不回滚已经完成的命令，保持原命令阶段语义。
func (s *ManualJobs) PipelineCommand(ctx context.Context, name, mode string) (domain.PipelinePolicy, error) {
	if !domain.IsPipelineQueue(name) {
		return domain.PipelinePolicy{}, fault(domain.Invalid, "Queue is not part of the photo pipeline")
	}
	var e error
	if mode == "resume" {
		e = s.pauses.ResumeQueue(ctx, name)
	} else {
		e = s.pauses.PauseQueue(ctx, name, mode == "temporary")
	}
	if e != nil {
		return domain.PipelinePolicy{}, e
	}
	return s.pauses.PipelinePolicy(ctx)
}
