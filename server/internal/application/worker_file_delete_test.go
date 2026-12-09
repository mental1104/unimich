package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"reflect"
	"testing"
)

// fileDeletionProbe 记录逐文件调用并注入故障/取消，验证错误继续和协作退出之间的界限。
type fileDeletionProbe struct {
	paths   []string
	failure error
	cancel  context.CancelFunc
}

// UnlinkWorkerFile 记录 path；首项可通知取消或返回 failure，后续项模拟正常操作。
func (p *fileDeletionProbe) UnlinkWorkerFile(_ context.Context, path string) error {
	p.paths = append(p.paths, path)
	if len(p.paths) == 1 {
		if p.cancel != nil {
			p.cancel()
		}
		return p.failure
	}
	return nil
}

// TestWorkerFileDeleteCancellation 验证普通文件错误继续，取消则停止后续文件，不将取消误报成功。
// t 的端口探针不验证文件内容；真实目录/权限/链接由独立原版文件差分覆盖。
func TestWorkerFileDeleteCancellation(t *testing.T) {
	job := ports.QueuedJob{Name: "FileDelete", Queue: "backgroundTask", Data: []byte(`{"files":["first","second"]}`)}
	probe := &fileDeletionProbe{failure: errors.New("filesystem failure")}
	service := NewWorkerFileDelete(probe)
	if outcome, err := service.HandleWorkerJob(context.Background(), job); err != nil || outcome != domain.WorkerJobSuccess || !reflect.DeepEqual(probe.paths, []string{"first", "second"}) {
		t.Fatalf("File error did not continue: %q %v paths=%v", outcome, err, probe.paths)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	probe = &fileDeletionProbe{cancel: cancel}
	service = NewWorkerFileDelete(probe)
	if outcome, err := service.HandleWorkerJob(ctx, job); !errors.Is(err, context.Canceled) || outcome != "" || !reflect.DeepEqual(probe.paths, []string{"first"}) {
		t.Fatalf("Cancellation did not stop files: %q %v paths=%v", outcome, err, probe.paths)
	}
	probe = &fileDeletionProbe{failure: context.DeadlineExceeded}
	service = NewWorkerFileDelete(probe)
	if _, err := service.HandleWorkerJob(context.Background(), job); !errors.Is(err, context.DeadlineExceeded) || len(probe.paths) != 1 {
		t.Fatal("File deadline was swallowed")
	}
}

// TestWorkerFileDeleteGuards 使用不可访问依赖确认错误队列/任务及提前取消不会触发删除。
func TestWorkerFileDeleteGuards(t *testing.T) {
	service := NewWorkerFileDelete(nil)
	for _, job := range []ports.QueuedJob{{Name: "AssetDelete", Queue: "backgroundTask"}, {Name: "FileDelete", Queue: "nikonPairing"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported file task reached deletion")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "FileDelete", Queue: "backgroundTask"}); !errors.Is(err, context.Canceled) {
		t.Fatal("Cancelled file task reached deletion")
	}
}
