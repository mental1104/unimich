package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

// TestJSONWideCharsetReference 核对冻结原iconv的配对Unicode样本；UTF-8视图不能代替孤立UTF-16码元的完整语义。
func TestJSONWideCharsetReference(t *testing.T) {
	data, err := os.ReadFile("testdata/original-json-wide-charset.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		PairedUnicodeOnly bool `json:"pairedUnicodeOnly"`
		Cases             []struct {
			Label         string `json:"label"`
			Charset       string `json:"charset"`
			DataBase64    string `json:"dataBase64"`
			DecodedBase64 string `json:"decodedBase64"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	if !reference.PairedUnicodeOnly || len(reference.Cases) == 0 {
		t.Fatal("Unexpected wide charset fixture scope")
	}
	for _, item := range reference.Cases {
		input, err := base64.StdEncoding.DecodeString(item.DataBase64)
		if err != nil {
			t.Fatal(err)
		}
		want, err := base64.StdEncoding.DecodeString(item.DecodedBase64)
		if err != nil {
			t.Fatal(err)
		}
		got, err := jsonBodyText(input, item.Charset)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s charset=%s got=%x want=%x error=%v", item.Label, item.Charset, got, want, err)
		}
	}
}
