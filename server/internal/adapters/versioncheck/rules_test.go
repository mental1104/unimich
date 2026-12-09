package versioncheck

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/dop251/goja"
)

// TestRulesIsolationAndCancellation 的 t 验证固定规则 VM 不暴露宿主入口，取消不会污染下一次正常调用。
func TestRulesIsolationAndCancellation(t *testing.T) {
	rules, err := NewRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"require", "process", "fetch"} {
		if value := rules.vm.Get(name); value != nil && !goja.IsUndefined(value) {
			t.Fatalf("Host capability exposed: %s", name)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := rules.WorkerReleaseAvailable(ctx, "stable", json.RawMessage(`"3.4.3"`)); !errors.Is(err, context.Canceled) {
		t.Fatal("Rule cancellation lost")
	}
	value, err := rules.WorkerReleaseAvailable(context.Background(), "stable", json.RawMessage(`"3.4.3"`))
	if err != nil || !value {
		t.Fatalf("Rules poisoned after cancellation: %v %v", value, err)
	}
}
