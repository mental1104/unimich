package jsonsyntax

import (
	"encoding/json"
	"os"
	"testing"
)

// TestFrozenJSONParseDiagnostics 对照原Node的37个实际JSON.parse结果，包含primitive、截断、Unicode和错误token。
// 只比较原始JSON编码消息，保留UTF16代理项；不将body-parser顶层限制误用于旧持久化JSON。
func TestFrozenJSONParseDiagnostics(t *testing.T) {
	raw, err := os.ReadFile("testdata/original-json-parse.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Input       string  `json:"input"`
			MessageJSON *string `json:"messageJSON"`
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if len(reference.Cases) != 37 {
		t.Fatal("Frozen parse cases missing")
	}
	for _, item := range reference.Cases {
		want := ""
		if item.MessageJSON != nil {
			want = *item.MessageJSON
		}
		if got := string(ParseMessage([]byte(item.Input))); got != want {
			t.Errorf("input=%q got=%s want=%s", item.Input, got, want)
		}
	}
}
