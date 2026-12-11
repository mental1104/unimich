package main

import (
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"testing"
)

// TestRemoteInventoryParallelism 核对计算/读取并发默认值及边界，错误配置不得静默扩容。
// t仅接收纯解析结果，不访问生产配置、队列或SSH。
func TestRemoteInventoryParallelism(t *testing.T) {
	for _, test := range []struct {
		raw                     string
		fallback, maximum, want int
		invalid                 bool
	}{
		{"", 2, 16, 2, false}, {"8", 2, 16, 8, false}, {"16", 2, 16, 16, false}, {"1", 2, 16, 1, false},
		{"0", 2, 16, 0, true}, {"17", 2, 16, 0, true}, {"invalid", 2, 16, 0, true},
		{"", 1, 4, 1, false}, {"2", 1, 4, 2, false}, {"4", 1, 4, 4, false},
		{"5", 1, 4, 0, true}, {"-1", 1, 4, 0, true},
	} {
		got, err := remoteInventoryParallelism(test.raw, test.fallback, test.maximum)
		if (err != nil) != test.invalid || (!test.invalid && got != test.want) {
			t.Fatal("Remote inventory parallelism validation differs")
		}
	}
}

// TestResumeCannotReplaceSealing 验证恢复选项不能缩小完整封存或样本运行的核验范围。
func TestResumeCannotReplaceSealing(t *testing.T) {
	for _, sample := range []bool{false, true} {
		for _, seal := range []bool{false, true} {
			batch := jobqueue.ContentIndexBatch{Sample: sample, Seal: seal}
			if resumeVerifiedInventory(true, batch) && (sample || seal) {
				t.Fatal("Resume bypassed full verification")
			}
			if resumeVerifiedInventory(false, batch) {
				t.Fatal("Resume enabled implicitly")
			}
		}
	}
	if !resumeVerifiedInventory(true, jobqueue.ContentIndexBatch{}) {
		t.Fatal("Explicit unsealed resume unavailable")
	}
}
