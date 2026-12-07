package domain

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestFutoCronFrozenReference 对照冻结 cron 4.4.0 的公开输入、构造校验和实际 UTC 下次触发时刻。
func TestFutoCronFrozenReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/futo-cron-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var rows []struct {
		Expression string
		Valid      bool
		At         string
		Next       *string
	}
	if e = json.Unmarshal(raw, &rows); e != nil {
		t.Fatal(e)
	}
	for _, row := range rows {
		// 每项直接对照独立 Node 产物，不在测试中调用 Go 解析器来生成期望值。
		t.Run(row.Expression, func(t *testing.T) {
			parsed, e := ParseFutoCron(row.Expression)
			if (e == nil) != row.Valid {
				t.Fatalf("parse validity differs from frozen reference: %v", e)
			}
			if row.Next == nil {
				return
			}
			at, e := time.Parse(time.RFC3339Nano, row.At)
			if e != nil {
				t.Fatal(e)
			}
			next, ok := parsed.Next(at)
			if !ok || next.UTC().Format("2006-01-02T15:04:05.000Z") != *row.Next {
				t.Fatalf("next execution differs from frozen reference: %s", next)
			}
			if !parsed.Matches(next) {
				t.Fatal("next execution does not match parsed fields")
			}
		})
	}
}
