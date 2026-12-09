package httpapi

import (
	"encoding/json"
	"os"
	"testing"
)

// TestPhotoEditMultipartFieldSourceReference 对照原append-field实际结果，验证数组/对象不能绕过标量DTO。
// 覆盖普通/重复/嵌套字段、稀疏巨大索引和无效路径；参照不由Go实现生成。
func TestPhotoEditMultipartFieldSourceReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/original-photo-edit-multipart.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference struct {
		Cases []struct {
			Label    string
			Fields   [][2]string
			Expected map[string]struct{ Type, Text string }
		}
	}
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	if len(reference.Cases) != 302 {
		t.Fatal("incomplete original multipart reference")
	}
	for _, sample := range reference.Cases {
		t.Run(sample.Label, func(t *testing.T) {
			fields := map[string]json.RawMessage{}
			for _, entry := range sample.Fields {
				appendPhotoEditField(fields, entry[0], entry[1])
			}
			for key, want := range sample.Expected {
				actual := fields[key]
				if kind := queueJSONType(actual); kind != want.Type {
					t.Fatalf("%s type differed: %s != %s", key, kind, want.Type)
				}
				if want.Type == "string" {
					var text string
					if e := json.Unmarshal(actual, &text); e != nil || text != want.Text {
						t.Fatalf("%s scalar differed", key)
					}
				}
			}
		})
	}
}
