package photoedit

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestStoredReportSourceReference 对照冻结原Zod实际结果，不用本实现重建预期。
// 每例检查接受/拒绝及全部规范化字段，包含旧报告、未知字段、nullable父版、数值和UTF-16边界。
func TestStoredReportSourceReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/original-report-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Cases []struct {
			Label      string
			Input      string
			Accepted   bool
			Normalized json.RawMessage
		}
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	if len(fixture.Cases) < 100 {
		t.Fatal("incomplete original report reference")
	}
	for _, sample := range fixture.Cases {
		t.Run(sample.Label, func(t *testing.T) {
			actual, e := NormalizeReport([]byte(sample.Input))
			if (e == nil) != sample.Accepted {
				t.Fatalf("schema acceptance differed: accepted=%v error=%v", sample.Accepted, e)
			}
			if e != nil {
				return
			}
			var got, want any
			if json.Unmarshal(actual, &got) != nil || json.Unmarshal(sample.Normalized, &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("normalized stored report differed: %s", actual)
			}
		})
	}
}
