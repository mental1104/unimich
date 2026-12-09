package storage

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestWorkerSidecarWriteFrozenArgs 的 t 对照真实 WriteTask 生成的参数，包括空值、Unicode、控制字符拒绝及列表。
func TestWorkerSidecarWriteFrozenArgs(t *testing.T) {
	raw, err := os.ReadFile("testdata/worker-sidecar-write-rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var rules []struct {
		Tags     map[string]any
		Args     []string
		Rejected bool
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatal(err)
	}
	if len(rules) != 13 {
		t.Fatal("Incomplete original argument reference")
	}
	for index, rule := range rules {
		args, err := workerSidecarWriteArgs("/tmp/1970.xmp", rule.Tags)
		if rule.Rejected {
			if err == nil {
				t.Fatalf("Rule %d accepted original rejected input", index)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(args, rule.Args) {
			t.Fatalf("Rule %d mismatch: %v %v want %v", index, args, err, rule.Args)
		}
	}
}
