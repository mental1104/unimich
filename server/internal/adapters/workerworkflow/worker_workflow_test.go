package workerworkflow

import (
	"context"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
)

// TestWorkerWorkflowInvalidWasmUsesActualSDK 验证官方SDK拒绝真实无效字节，不以永远重建实例维持无界等待。
// 这是原JS generic-pool错误循环的明确差异，仅验证原生边界，不伪称原方法已完成返回对照。
func TestWorkerWorkflowInvalidWasmUsesActualSDK(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	runtime, err := NewWorkerWorkflowRuntime(nil, time.Now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close(ctx)
	if err = runtime.LoadWorkerWorkflowPlugin(ctx, ports.WorkerWorkflowPlugin{ID: "synthetic", Name: "synthetic", Version: "1.0.0", Wasm: []byte("invalid wasm")}, true); err == nil {
		t.Fatal("invalid WASM unexpectedly loaded")
	}
	if ctx.Err() != nil {
		t.Fatal("invalid WASM load failed to return before bounded context")
	}
}

// TestWorkerWorkflowTokensRequireCurrentRuntime 验证本轮真实签名仅在所属启动实例内有效，不泄漏或持久化任何令牌。
func TestWorkerWorkflowTokensRequireCurrentRuntime(t *testing.T) {
	now := func() time.Time { return time.Unix(100, 0) }
	first, err := NewWorkerWorkflowRuntime(nil, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewWorkerWorkflowRuntime(nil, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := first.SignWorkerWorkflow("synthetic-owner")
	if err != nil {
		t.Fatal(err)
	}
	user, err := first.verify(token)
	if err != nil || user != "synthetic-owner" {
		t.Fatal("own signed token rejected")
	}
	if _, err = second.verify(token); err == nil {
		t.Fatal("token crossed runtime secret boundary")
	}
}
