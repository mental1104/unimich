package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestPhotoEditEncodingSourceReference 对照原冻结compression/negotiator真实选择，包含quality、通配、禁止和重复字段。
func TestPhotoEditEncodingSourceReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/original-photo-edit-encoding.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct{ Header, Expected string }
	if json.Unmarshal(raw, &cases) != nil || len(cases) < 40 {
		t.Fatal("missing original encoding reference")
	}
	for _, sample := range cases {
		t.Run(sample.Header, func(t *testing.T) {
			if actual := photoEditEncoding(sample.Header); actual != sample.Expected {
				t.Fatalf("encoding differed: got %s want %s", actual, sample.Expected)
			}
		})
	}
}

// TestJSONNoTransform 验证真实JSON响应保留no-transform、已有Vary与原文，其他相似指令仍参与压缩协商。
func TestJSONNoTransform(t *testing.T) {
	for _, sample := range []struct {
		control string
		blocked bool
	}{
		{"no-transform", true}, {"private, NO-TRANSFORM", true}, {"\u00a0no-transform\ufeff", true},
		{"synthetic-no-transform", false}, {"no-transform=1", false}, {"\u0085no-transform", false},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("Accept-Encoding", "gzip")
		photoEditResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", sample.control)
			writeJSON(w, 400, map[string]string{"message": strings.Repeat("validation detail ", 100)})
		})).ServeHTTP(w, r)
		if sample.blocked {
			if w.Header().Get("Vary") != "" || w.Header().Get("Content-Encoding") != "" || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("no-transform altered response: %q", sample.control)
			}
		} else if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("similar directive suppressed compression: %q", sample.control)
		}
	}
	w := httptest.NewRecorder()
	w.Header().Set("Cache-Control", "no-transform")
	w.Header().Set("Vary", "Origin")
	panoramaTextHeaders(w, []byte(`{}`))
	if w.Header().Get("Vary") != "Origin" {
		t.Fatal("existing vary changed")
	}
}
