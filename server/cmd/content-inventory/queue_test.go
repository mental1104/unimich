package main

import "testing"

// TestRemoteInventoryParallelism 核对计算/读取并发默认值及边界，错误配置不得静默扩容。
// t仅接收纯解析结果，不访问生产配置、队列或SSH。
func TestRemoteInventoryParallelism(t *testing.T) {
	for _, test := range []struct {
		raw                     string
		fallback, maximum, want int
		invalid                 bool
	}{
		{"", 2, 8, 2, false}, {"8", 2, 8, 8, false}, {"1", 2, 8, 1, false},
		{"0", 2, 8, 0, true}, {"9", 2, 8, 0, true}, {"invalid", 2, 8, 0, true},
		{"", 1, 4, 1, false}, {"2", 1, 4, 2, false}, {"4", 1, 4, 4, false},
		{"5", 1, 4, 0, true}, {"-1", 1, 4, 0, true},
	} {
		got, err := remoteInventoryParallelism(test.raw, test.fallback, test.maximum)
		if (err != nil) != test.invalid || (!test.invalid && got != test.want) {
			t.Fatal("Remote inventory parallelism validation differs")
		}
	}
}
