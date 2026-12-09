package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// bootstrapCancellationProbe 在明确启动边界取消，记录已发生副作用，不伪称模拟了 PG 锁或 Redis。
type bootstrapCancellationProbe struct {
	stage  string
	cancel context.CancelFunc
	calls  []string
}

// record 记录阶段 name，命中目标时取消当前任务；已记录写入/入队不补偿。
func (p *bootstrapCancellationProbe) record(name string) {
	p.calls = append(p.calls, name)
	if p.stage == name {
		p.cancel()
	}
}

// TryWorkerVersionLeadership 返回已获锁边界，可在取得领导权后取消，阻止首次检查。
func (p *bootstrapCancellationProbe) TryWorkerVersionLeadership(context.Context) (bool, error) {
	p.record("leader")
	return true, nil
}

// WithWorkerVersionHistoryLock 记录临界区取得后执行 callback，取消后的内部阶段必须由用例拒绝。
func (p *bootstrapCancellationProbe) WithWorkerVersionHistoryLock(_ context.Context, callback func() error) error {
	p.record("history-lock")
	return callback()
}

// LatestWorkerVersion 返回需要补建记忆的旧版本，并允许在读取完成后取消。
func (p *bootstrapCancellationProbe) LatestWorkerVersion(context.Context) (*string, error) {
	p.record("read")
	value := "1.128.9"
	return &value, nil
}

// AppendWorkerVersion 记录一次已完成历史提交，取消不能声称该提交被撤回。
func (p *bootstrapCancellationProbe) AppendWorkerVersion(context.Context, string) error {
	p.record("append")
	return nil
}

// HandleWorkerJob 返回首次检查 skipped，仅验证启动流程对取消的传播，不执行 HTTP。
func (p *bootstrapCancellationProbe) HandleWorkerJob(context.Context, ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	p.record("check")
	return domain.WorkerJobSkipped, nil
}

// WorkerVersionNeedsMemories 返回旧版本需要补建，可在规则返回时取消，阻止新历史写入。
func (p *bootstrapCancellationProbe) WorkerVersionNeedsMemories(context.Context, string) (bool, error) {
	p.record("rules")
	return true, nil
}

// QueueWorkerVersionCheck 不应由本测试直接触发；cron 注册不等于 cron 已经到时执行。
func (p *bootstrapCancellationProbe) QueueWorkerVersionCheck(context.Context) error {
	p.record("unexpected-tick")
	return nil
}

// QueueWorkerMemoryGeneration 记录一次已完成补建入队，取消后外层仍必须报告取消而非成功。
func (p *bootstrapCancellationProbe) QueueWorkerMemoryGeneration(context.Context) error {
	p.record("memory")
	return nil
}

// ScheduleWorkerVersionCheck 记录注册完成后的取消；不启动真实计时器或触发 tick。
func (p *bootstrapCancellationProbe) ScheduleWorkerVersionCheck(context.Context, int, func(context.Context) error) error {
	p.record("schedule")
	return nil
}

// TestWorkerVersionBootstrapCancellation 的 t 证明八个取消边界不启动后续阶段，已完成提交/入队不回滚。
func TestWorkerVersionBootstrapCancellation(t *testing.T) {
	stages := []string{"leader", "check", "schedule", "history-lock", "read", "rules", "append", "memory"}
	for index, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probe := &bootstrapCancellationProbe{stage: stage, cancel: cancel}
			bootstrap := NewWorkerVersionBootstrap("3.4.2", probe, probe, probe, probe, probe, func() float64 { return 0.25 })
			if err := bootstrap.Bootstrap(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("Bootstrap cancellation lost: %v", err)
			}
			if len(probe.calls) != index+1 {
				t.Fatalf("Cancelled bootstrap crossed boundary: %v", probe.calls)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	bootstrap := NewWorkerVersionBootstrap("3.4.2", nil, nil, nil, nil, nil, nil)
	if err := bootstrap.Bootstrap(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("Early bootstrap cancellation lost")
	}
}
