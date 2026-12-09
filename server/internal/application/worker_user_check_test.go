package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

// userCheckProbe 验证配置→查询→入队的短路边界，不替代真实 SQL/BullMQ 差分。
type userCheckProbe struct {
	configErr, queryErr, queueErr error
	queries, batches              int
	cancel                        context.CancelFunc
}

// WorkerUserDeleteDays 返回 7 天测试策略或 configErr；ctx 的取消由应用守卫检查。
func (p *userCheckProbe) WorkerUserDeleteDays(context.Context) (int, error) { return 7, p.configErr }

// WorkerUsersBefore 模拟 cutoff 查询阶段，可在查询返回前触发取消；不会修改实际用户。
func (p *userCheckProbe) WorkerUsersBefore(context.Context, time.Time) ([]string, error) {
	p.queries++
	if p.cancel != nil {
		p.cancel()
	}
	return []string{"fixture-user"}, p.queryErr
}

// QueueWorkerUserDeletes 计数 ids 批次并保留 queueErr 的身份，不连接真实 Redis。
func (p *userCheckProbe) QueueWorkerUserDeletes(_ context.Context, ids []string) error {
	p.batches++
	return p.queueErr
}

// TestUserCheckFailureBoundaries 的 t 验证各阶段错误停止后续副作用、取消和错误任务不能执行依赖。
func TestUserCheckFailureBoundaries(t *testing.T) {
	failure := errors.New("user check boundary failure")
	for _, stage := range []string{"config", "query", "queue", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probe := &userCheckProbe{}
			expected := failure
			switch stage {
			case "config":
				probe.configErr = failure
			case "query":
				probe.queryErr = failure
			case "queue":
				probe.queueErr = failure
			case "cancel":
				probe.cancel = cancel
				expected = context.Canceled
			}
			service := NewWorkerUserDeleteCheck(probe, probe, probe, func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) })
			_, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "UserDeleteCheck"})
			if !errors.Is(err, expected) {
				t.Fatalf("Lost stage error: %v", err)
			}
			if stage == "config" && probe.queries != 0 {
				t.Fatal("Query ran after config failure")
			}
			if stage != "queue" && probe.batches != 0 {
				t.Fatal("Enqueue ran after failure or cancellation")
			}
		})
	}
	service := NewWorkerUserDeleteCheck(nil, nil, nil, nil)
	for _, job := range []ports.QueuedJob{{Queue: "backgroundTask", Name: "UserDelete"}, {Queue: "other", Name: "UserDeleteCheck"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported job accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "UserDeleteCheck"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Early cancellation lost")
	}
}
