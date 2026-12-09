package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

// duplicateGuardLedger 的所有方法均拒绝被调用：用于证明未知路由/取消在记账之前结束，不代替真实账本验收。
type duplicateGuardLedger struct{ t *testing.T }

// StartWorkerTask 对未授权路由的阶段开始立即报错，防止守卫测试漏掉隐式数据库副作用。
func (l duplicateGuardLedger) StartWorkerTask(context.Context, domain.WorkerTaskRef) error {
	l.t.Fatal("Unexpected ledger start")
	return nil
}

// FinishWorkerTask 对未执行任务的结束记账立即报错。
func (l duplicateGuardLedger) FinishWorkerTask(context.Context, domain.WorkerTaskRef, domain.WorkerJobOutcome) error {
	l.t.Fatal("Unexpected ledger finish")
	return nil
}

// FailWorkerTask 对守卫之外的失败记账立即报错。
func (l duplicateGuardLedger) FailWorkerTask(context.Context, domain.WorkerTaskRef, error, bool) error {
	l.t.Fatal("Unexpected ledger failure")
	return nil
}

// TestWorkerDuplicateRoutingGuard 验证 t 的未知名字、错误队列及提前取消不触发业务、公共指标或阶段账本。
func TestWorkerDuplicateRoutingGuard(t *testing.T) {
	probe := &sidecarLifecycleProbe{}
	worker, err := NewWorkerDuplicateTasks(probe, duplicateGuardLedger{t}, probe, probe)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []ports.QueuedJob{{Queue: "duplicateDetection", Name: "unknown"}, {Queue: "sidecar", Name: "AssetDetectDuplicates"}} {
		var permanent *domain.UnrecoverableJobError
		if !errors.As(worker.Run(context.Background(), job), &permanent) {
			t.Fatal("Unknown job was not rejected")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(worker.Run(ctx, ports.QueuedJob{Queue: "duplicateDetection", Name: "AssetDetectDuplicates"}), context.Canceled) {
		t.Fatal("Cancellation was not propagated")
	}
	if len(probe.trace) != 0 {
		t.Fatalf("Guard emitted lifecycle events: %v", probe.trace)
	}
	if _, err := NewWorkerDuplicateTasks(probe, nil, probe, probe); err == nil {
		t.Fatal("Missing ledger accepted")
	}
}
