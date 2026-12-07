package globmatch

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

// TestFrozenPicomatch 验证冻结Node规则的实际判断，覆盖大小写、点目录、否定、brace和extglob，不调用Node。
func TestFrozenPicomatch(t *testing.T) {
	raw, err := os.ReadFile("vendor/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Path, Pattern string
			Matches       bool
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	matcher, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range reference.Cases {
		actual, err := matcher.Match(context.Background(), c.Path, c.Pattern)
		if err != nil || actual != c.Matches {
			t.Fatalf("Glob mismatch: %s %s: %v %v", c.Path, c.Pattern, actual, err)
		}
	}
}
