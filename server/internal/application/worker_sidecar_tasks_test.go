package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"reflect"
	"testing"
)

// sidecarLifecycleProbe 是显式控制流边界，记录调用并返回指定业务错误；不伪装成文件/Redis 的真实验收。
type sidecarLifecycleProbe struct {
	trace   []string
	outcome domain.WorkerJobOutcome
	failure error
}

// HandleWorkerJob 记录实际路由的任务名并返回指定 outcome/failure，不修改输入负载。
func (p *sidecarLifecycleProbe) HandleWorkerJob(_ context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	p.trace = append(p.trace, job.Name)
	return p.outcome, p.failure
}

// JobStarted 记录指标开始边界；真实指标规则另由现有原方法差分验证。
func (p *sidecarLifecycleProbe) JobStarted(context.Context, ports.QueuedJob) error {
	p.trace = append(p.trace, "start")
	return nil
}

// JobSucceeded 记录实际 response 已进入成功事件，不将 failed 流水线也记为成功。
func (p *sidecarLifecycleProbe) JobSucceeded(context.Context, ports.QueuedJob, domain.WorkerJobOutcome) error {
	p.trace = append(p.trace, "success")
	return nil
}

// JobErrored 记录管理员检查之后的错误指标边界，不吞原业务错误。
func (p *sidecarLifecycleProbe) JobErrored(context.Context, ports.QueuedJob, error) error {
	p.trace = append(p.trace, "error")
	return nil
}

// JobCompleted 记录 finally 的指标回收，在业务失败时也必须调用。
func (p *sidecarLifecycleProbe) JobCompleted(context.Context, ports.QueuedJob) error {
	p.trace = append(p.trace, "complete")
	return nil
}

// HasAdmin 返回没有管理员的明确边界，源版仍继续执行下一错误指标监听器。
func (p *sidecarLifecycleProbe) HasAdmin(context.Context) (bool, error) {
	p.trace = append(p.trace, "admin")
	return false, nil
}

// AfterWorkerJob 记录后续边界；实际派发已由真实 PG/BullMQ 对照验证。
func (p *sidecarLifecycleProbe) AfterWorkerJob(context.Context, ports.QueuedJob, domain.WorkerJobOutcome) error {
	p.trace = append(p.trace, "next")
	return nil
}

// TestWorkerSidecarLifecycle 的 t 验证完整路由不吞流水线错误、failed 为不可重试、void 不派发及 finally 总是回收。
func TestWorkerSidecarLifecycle(t *testing.T) {
	for _, f := range []struct {
		name    string
		outcome domain.WorkerJobOutcome
		failure bool
		want    []string
	}{
		{"SidecarCheck", domain.WorkerJobSuccess, false, []string{"start", "SidecarCheck", "success", "next", "complete"}},
		{"SidecarWrite", domain.WorkerJobSkipped, false, []string{"start", "SidecarWrite", "success", "next", "complete"}},
		{"SidecarCheck", "", false, []string{"start", "SidecarCheck", "success", "complete"}},
		{"SidecarWrite", domain.WorkerJobFailed, false, []string{"start", "SidecarWrite", "admin", "error", "complete"}},
		{"SidecarQueueAll", "", true, []string{"start", "SidecarQueueAll", "admin", "error", "complete"}},
	} {
		t.Run(f.name+string(f.outcome), func(t *testing.T) {
			probe := &sidecarLifecycleProbe{outcome: f.outcome}
			if f.failure {
				probe.failure = errors.New("synthetic pipeline failure")
			}
			worker, err := NewWorkerSidecarTasks(SidecarWorkerHandlers{probe, probe}, probe, probe, probe)
			if err != nil {
				t.Fatal(err)
			}
			err = worker.Run(context.Background(), ports.QueuedJob{Queue: "sidecar", Name: f.name, MaxAttempts: 3})
			if !reflect.DeepEqual(probe.trace, f.want) {
				t.Fatalf("Lifecycle order: %v want %v", probe.trace, f.want)
			}
			var permanent *domain.UnrecoverableJobError
			if f.outcome == domain.WorkerJobFailed {
				if !errors.As(err, &permanent) {
					t.Fatalf("Failed outcome was retryable: %v", err)
				}
			} else if f.failure {
				if !errors.Is(err, probe.failure) {
					t.Fatalf("Pipeline failure swallowed: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestWorkerSidecarUnknownTask 的 t 验证未知任务/错误队列被保留为不可重试失败，且不调用任何业务或事件。
func TestWorkerSidecarUnknownTask(t *testing.T) {
	probe := &sidecarLifecycleProbe{}
	worker, err := NewWorkerSidecarTasks(SidecarWorkerHandlers{probe, probe}, probe, probe, probe)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []ports.QueuedJob{{Queue: "sidecar", Name: "FutureTask"}, {Queue: "backgroundTask", Name: "SidecarWrite"}} {
		var permanent *domain.UnrecoverableJobError
		if err := worker.Run(context.Background(), job); !errors.As(err, &permanent) {
			t.Fatalf("Unknown task accepted: %v", err)
		}
	}
	if len(probe.trace) != 0 {
		t.Fatalf("Unknown task produced effects: %v", probe.trace)
	}
}
