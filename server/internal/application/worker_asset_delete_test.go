package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

// TestWorkerAssetDeletionGuards 使用不可访问的依赖验证删除任务的入口守卫，拒绝未知队列/任务及已取消执行。
// t 只检查危险写入前的路由边界；实际业务/部分提交由原版 PostgreSQL 差分覆盖。
func TestWorkerAssetDeletionGuards(t *testing.T) {
	service := NewWorkerAssetDeletion(nil, nil, nil, nil)
	for _, job := range []ports.QueuedJob{{Name: "AssetDelete", Queue: "nikonPairing"}, {Name: "FileDelete", Queue: "backgroundTask"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unsupported deletion task reached dependencies")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "AssetDelete", Queue: "backgroundTask"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancelled deletion reached dependencies: %v", err)
	}
}
