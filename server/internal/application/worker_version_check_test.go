package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// versionCancelProbe 在明确阶段结束时取消，验证后续读取/写入/广播不再开始，已提交状态不补偿。
type versionCancelProbe struct {
	stage  string
	cancel context.CancelFunc
	calls  []string
}

// record 标记 name 阶段，匹配 stage 时取消当前任务；不模拟任务确认或数据库回滚。
func (p *versionCancelProbe) record(name string) {
	p.calls = append(p.calls, name)
	if name == p.stage {
		p.cancel()
	}
}

// WorkerVersionPolicy 返回已启用 stable 策略，可在配置阶段取消。
func (p *versionCancelProbe) WorkerVersionPolicy(context.Context) (ports.WorkerVersionPolicy, error) {
	p.record("config")
	return ports.WorkerVersionPolicy{Enabled: true, Channel: "stable"}, nil
}

// ReadWorkerVersionState 返回无上次检查记录，可在读后取消。
func (p *versionCancelProbe) ReadWorkerVersionState(context.Context) (json.RawMessage, error) {
	p.record("read")
	return nil, nil
}

// LatestWorkerRelease 返回有效发布数据，可在网络边界后取消。
func (p *versionCancelProbe) LatestWorkerRelease(context.Context, string) (ports.WorkerLatestRelease, error) {
	p.record("fetch")
	return ports.WorkerLatestRelease{Version: json.RawMessage(`"3.4.3"`)}, nil
}

// SaveWorkerVersionState 记录一次写入阶段，可在完成后取消；测试不会声称该状态被回滚。
func (p *versionCancelProbe) SaveWorkerVersionState(context.Context, json.RawMessage) error {
	p.record("save")
	return nil
}

// WorkerReleaseAvailable 返回可用结果，可在规则边界后取消。
func (p *versionCancelProbe) WorkerReleaseAvailable(context.Context, string, json.RawMessage) (bool, error) {
	p.record("rules")
	return true, nil
}

// NotifyWorkerNewRelease 记录广播边界，可在已发通知后取消，外层必须返回取消而非确认 success。
func (p *versionCancelProbe) NotifyWorkerNewRelease(context.Context, domain.ReleaseNotification) error {
	p.record("notify")
	return nil
}

// TestWorkerVersionCancellation 的 t 核验六个阶段的取消及提前取消/任务守卫，补齐原 JS 没有 ctx 的退出边界。
func TestWorkerVersionCancellation(t *testing.T) {
	for index, stage := range []string{"config", "read", "fetch", "save", "rules", "notify"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probe := &versionCancelProbe{stage: stage, cancel: cancel}
			service := NewWorkerVersionCheck("production", probe, probe, probe, probe, probe, func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) })
			outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "VersionCheck"})
			if outcome != "" || !errors.Is(err, context.Canceled) || len(probe.calls) != index+1 {
				t.Fatalf("Cancellation crossed boundary: %q %v %v", outcome, err, probe.calls)
			}
		})
	}
	service := NewWorkerVersionCheck("production", nil, nil, nil, nil, nil, nil)
	for _, job := range []ports.QueuedJob{{Queue: "other", Name: "VersionCheck"}, {Queue: "backgroundTask", Name: "FileDelete"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported version job accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "VersionCheck"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Early cancellation lost")
	}
}
