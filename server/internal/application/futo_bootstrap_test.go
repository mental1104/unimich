package application

import (
	"context"
	"errors"
	"testing"
)

// TestFutoBootstrapLifecycle 验证失败可观察、重建期间保留旧状态、恢复成功不清除原内部错误。
func TestFutoBootstrapLifecycle(t *testing.T) {
	s := NewFutoBootstrap()
	if status, detail := s.Snapshot(); status != "not-ready" || detail != "" {
		t.Fatal("Unexpected initial state")
	}
	s.Run(context.Background(), func(ctx context.Context) error { return errors.New("synthetic initialization failure") })
	if status, detail := s.Snapshot(); status != "error" || detail != "synthetic initialization failure" {
		t.Fatal("Failure was hidden")
	}
	s.Run(context.Background(), func(ctx context.Context) error {
		if status, _ := s.Snapshot(); status != "error" {
			t.Fatal("Reinitialization reset observable state")
		}
		return nil
	})
	if status, detail := s.Snapshot(); status != "ready" || detail != "synthetic initialization failure" {
		t.Fatal("Recovery changed original state semantics")
	}
}
