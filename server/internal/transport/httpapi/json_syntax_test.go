package httpapi

import (
	"encoding/json"
	"os"
	"testing"
)

// TestOriginalJSONSyntax 比较冻结body-parser/V8的公开真实诊断，覆盖截断、错误token、Unicode和严格顶层值。
// messageJSON保留非配对UTF-16代理项的原JSON转义，不能先解码为Go字符串后丢失差异。
func TestOriginalJSONSyntax(t *testing.T) {
	data, err := os.ReadFile("testdata/original-json-parser.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Input       string  `json:"input"`
			MessageJSON *string `json:"messageJSON"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	for _, item := range reference.Cases {
		got := jsonBodySyntaxMessage([]byte(item.Input))
		want := ""
		if item.MessageJSON != nil {
			want = *item.MessageJSON
		}
		if string(got) != want {
			t.Errorf("input=%q\ngot=%s\nwant=%s", item.Input, got, want)
		}
	}
}
