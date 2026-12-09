package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerOCRTasks 组合两个OCR主体、实际阶段账本与原公共事件；不拥有连接或启动消费者。
type WorkerOCRTasks struct{ execution *WorkerExecution }

// NewWorkerOCRTasks 借用完整 handler/ledger/metrics/admins，缺少依赖直接报错，不能跳过记账。
func NewWorkerOCRTasks(handler ports.WorkerJobHandler, ledger ports.WorkerTaskLedger, metrics ports.WorkerJobEvents, admins ports.WorkerAdminPresence) (*WorkerOCRTasks, error) {
	if handler == nil || ledger == nil || metrics == nil || admins == nil {
		return nil, errors.New("complete OCR worker dependencies required")
	}
	lifecycle := &backgroundWorkerLifecycle{metrics: metrics, admins: admins}
	return &WorkerOCRTasks{NewWorkerExecution(handler, lifecycle, ledger, ocrWorkerTerminal{})}, nil
}

// IsOCRWorkerJob 精确限定原队列和两个线名，拒绝未实现任务污染指标和账本。
func IsOCRWorkerJob(job ports.QueuedJob) bool {
	return job.Queue == "ocr" && (job.Name == "Ocr" || job.Name == "OcrQueueAll")
}

// Run 在 ctx 下执行原流水线，普通错误有界重试，failed outcome 永久失败；取消向消费者传播。
func (s *WorkerOCRTasks) Run(ctx context.Context, job ports.QueuedJob) error {
	if !IsOCRWorkerJob(job) {
		return &domain.UnrecoverableJobError{Message: "unsupported OCR worker job: " + job.Name}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.execution.Run(ctx, job)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// ocrWorkerTerminal 保留原 JobService.onDone 对OCR无下游分支的行为，不生成元数据等额外任务。
type ocrWorkerTerminal struct{}

// AfterWorkerJob 在 ctx 下验证 job 属于终端队列；outcome 已由执行器限制为成功或跳过。
func (ocrWorkerTerminal) AfterWorkerJob(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if !IsOCRWorkerJob(job) {
		return errors.New("unsupported OCR worker follow-up")
	}
	return ctx.Err()
}
