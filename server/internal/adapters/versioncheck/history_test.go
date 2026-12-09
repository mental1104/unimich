package versioncheck

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// TestHistoryRulesShareVM 的 t 验证历史解析/异常/取消与发布比较交错后，角色共用 VM 不残留错误状态。
func TestHistoryRulesShareVM(t *testing.T) {
	rules, err := NewRules()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := rules.WorkerVersionNeedsMemories(ctx, "1.128.9"); !errors.Is(err, context.Canceled) {
		t.Fatal("History rule cancellation lost")
	}
	if _, err := rules.WorkerVersionNeedsMemories(context.Background(), "invalid"); err == nil || err.Error() != "Invalid Version: invalid" {
		t.Fatalf("Original parse error changed: %v", err)
	}
	for _, previous := range []string{"1.128.9", "1.129.0"} {
		needs, err := rules.WorkerVersionNeedsMemories(context.Background(), previous)
		if err != nil || needs != (previous == "1.128.9") {
			t.Fatalf("History decision changed: %s %v %v", previous, needs, err)
		}
		available, err := rules.WorkerReleaseAvailable(context.Background(), "stable", json.RawMessage(`"3.4.3"`))
		if err != nil || !available {
			t.Fatalf("Shared release rules poisoned: %v %v", available, err)
		}
	}
}
