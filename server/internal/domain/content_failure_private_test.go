package domain

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestContentInventoryFailureEvidence 仅在显式私有诊断夹具下稳定分类既有失败，不写原片或索引。
// 默认跳过；路径和细节只写同一0700临时目录的报告，测试输出不包含私人路径或元数据。
func TestContentInventoryFailureEvidence(t *testing.T) {
	input := os.Getenv("UNIMICH_CONTENT_FAILURE_INPUT")
	if input == "" {
		t.Skip("Private failure evidence required")
	}
	if !strings.HasPrefix(input, "/tmp/content-failure-evidence-") || filepath.Base(input) != "sources.json" {
		t.Fatal("Private temporary fixture required")
	}
	raw, err := os.ReadFile(input)
	if err != nil {
		t.Fatal("Failure fixture unavailable")
	}
	var paths []string
	if json.Unmarshal(raw, &paths) != nil || len(paths) > 50 {
		t.Fatal("Invalid failure fixture")
	}
	type result struct {
		Index  int    `json:"index"`
		Error  string `json:"error"`
		Kind   string `json:"kind,omitempty"`
		Format string `json:"format,omitempty"`
	}
	results := []result{}
	for i, path := range paths {
		file, cause := os.Open(path)
		if cause != nil {
			results = append(results, result{Index: i, Error: "source-unreadable"})
			continue
		}
		e, cause := InspectContentStream(context.Background(), file)
		_ = file.Close()
		r := result{Index: i, Kind: e.Kind, Format: e.Format}
		if cause != nil {
			r.Error = cause.Error()
		}
		results = append(results, r)
	}
	data, err := json.Marshal(results)
	if err != nil {
		t.Fatal("Failure report encoding failed")
	}
	if os.WriteFile(filepath.Join(filepath.Dir(input), "diagnosis.json"), data, 0600) != nil {
		t.Fatal("Failure report unavailable")
	}
	t.Logf("Inspected %d authorized failure samples; details retained privately", len(results))
}
