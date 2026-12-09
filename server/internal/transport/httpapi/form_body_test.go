package httpapi

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestOriginalFormParser 对照原body-parser/qs的真实解析结果，不把JSON对象属性顺序当作字段结构差异。
// 返回值比较保留重复字段数组的顺序和类型，参数超限必须与原组件一起拒绝。
func TestOriginalFormParser(t *testing.T) {
	data, err := os.ReadFile("testdata/original-form-parser.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Cases []struct {
			Input     string          `json:"input"`
			Charset   string          `json:"charset"`
			Value     json.RawMessage `json:"value"`
			ErrorType string          `json:"errorType"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	for index, item := range reference.Cases {
		got, _, failure := formBodyJSON(item.Input, item.Charset)
		if item.ErrorType != "" {
			if failure == nil {
				t.Errorf("case %d: missing original rejection", index)
			}
			continue
		}
		if failure != nil {
			t.Errorf("case %d: %v", index, failure)
			continue
		}
		var actual, expected any
		if err = json.Unmarshal(got, &actual); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(item.Value, &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Errorf("case %d input=%q\ngot=%s\nwant=%s", index, item.Input, got, item.Value)
		}
	}
}
