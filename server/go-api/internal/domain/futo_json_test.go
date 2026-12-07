package domain

import (
	"encoding/json"
	"testing"
)

// TestFutoJSONEscaping 固定冻结 Node JSON.stringify 的分隔符、HTML 和字面反斜杠语义。
func TestFutoJSONEscaping(t *testing.T) {
	got, e := FutoJSON("<1970>\u2028\\u2028\u2029\\\\u2029\n")
	if e != nil {
		t.Fatal(e)
	}
	want := "\"<1970>\u2028\\\\u2028\u2029\\\\\\\\u2029\\n\""
	if string(got) != want {
		t.Fatalf("unexpected JSON escaping: %q", got)
	}
}

// TestMergeFutoJSONOrder 固定覆盖原值不移动位置与数字属性前置，避免事件名仅正文相等但字节不同。
func TestMergeFutoJSONOrder(t *testing.T) {
	got, e := MergeFutoJSON(json.RawMessage(`{"name":"first","10":"ten","2":"two","metrics":0}`), json.RawMessage(`{"name":"last","id":"1970","01":"not-index"}`))
	if e != nil {
		t.Fatal(e)
	}
	if string(got) != `{"2":"two","10":"ten","name":"last","metrics":0,"id":"1970","01":"not-index"}` {
		t.Fatalf("unexpected property order: %s", got)
	}
}
