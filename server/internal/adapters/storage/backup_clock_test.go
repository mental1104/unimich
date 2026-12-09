package storage

import (
	"encoding/json"
	"os"
	"testing"
)

// TestBackupClockFrozenReference 比较冻结ExifDateTime实际解析结果，包括拒绝后的DTO回退边界；不从本实现生成预期。
func TestBackupClockFrozenReference(t *testing.T) {
	data, err := os.ReadFile("testdata/backup-date-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	// reference 保留原解析器是否接收及生成日历，不依赖被测实现判断输入合法性。
	type reference struct {
		Label, Value   string
		ParserAccepted bool
		ParserClock    *string
	}
	var fixture struct{ Rows, ParserCases []reference }
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Rows) < 25 {
		t.Fatal("Incomplete date reference")
	}
	for _, sample := range append(fixture.Rows, fixture.ParserCases...) {
		t.Run(sample.Label, func(t *testing.T) {
			clock, accepted := backupParsedClock(sample.Value)
			if accepted != sample.ParserAccepted {
				t.Fatalf("Date acceptance mismatch: %q got %v", sample.Value, accepted)
			}
			if accepted && clock.Format("20060102_150405") != *sample.ParserClock {
				t.Fatalf("Date clock mismatch: %v", clock)
			}
		})
	}
}
