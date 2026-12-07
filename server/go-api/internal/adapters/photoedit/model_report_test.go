package photoedit

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestModelAndWrittenReportReference 对照冻结原Zod和Markdown函数的真实结果；包含旧/新方案及非法模型数据。
// 接受的报告必须逐字节匹配Markdown和缩进JSON，并验证实际临时写入、重命名和历史版本隔离。
func TestModelAndWrittenReportReference(t *testing.T) {
	raw, e := os.ReadFile("testdata/original-model-report-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference struct {
		Cases []struct {
			Label, Input       string
			ModelAccepted      bool
			Model              json.RawMessage
			Markdown, Document *string
		}
	}
	if e = json.Unmarshal(raw, &reference); e != nil {
		t.Fatal(e)
	}
	if len(reference.Cases) < 100 {
		t.Fatal("incomplete source reference")
	}
	for _, sample := range reference.Cases {
		t.Run(sample.Label, func(t *testing.T) {
			var input struct {
				Kind     string                     `json:"kind"`
				Source   string                     `json:"source"`
				Original domain.PhotoEditHistogram  `json:"original"`
				Edited   domain.PhotoEditHistogram  `json:"edited"`
				Parent   *domain.PhotoEditHistogram `json:"parent"`
				Plan     json.RawMessage            `json:"plan"`
				Review   json.RawMessage            `json:"review"`
			}
			if e := decodeReportJSON([]byte(sample.Input), &input); e != nil {
				t.Fatal(e)
			}
			var model json.RawMessage
			var failure error
			if input.Kind == "codex" {
				model, failure = normalizePlan(input.Plan)
			} else {
				model, failure = normalizeReview(input.Review)
			}
			if (failure == nil) != sample.ModelAccepted {
				t.Fatalf("model schema differed: %v", failure)
			}
			if failure == nil {
				var got, want any
				_ = json.Unmarshal(model, &got)
				_ = json.Unmarshal(sample.Model, &want)
				if !reflect.DeepEqual(got, want) {
					t.Fatal("normalized model differed")
				}
			}
			if sample.Document == nil {
				return
			}
			files := Files{Root: t.TempDir()}
			owner, id := domain.NewFutoUUID(), domain.NewFutoUUID()
			directory := filepath.Join(files.Root, owner, id)
			if e := os.MkdirAll(directory, 0700); e != nil {
				t.Fatal(e)
			}
			sentinel := filepath.Join(directory, "image.jpg")
			if e := os.WriteFile(sentinel, []byte("owned synthetic upload"), 0600); e != nil {
				t.Fatal(e)
			}
			report := domain.PhotoEditAnalysisReport{Kind: input.Kind, Source: input.Source, Original: input.Original, Parent: input.Parent, Edited: input.Edited, Plan: input.Plan, Review: input.Review}
			if e := files.SaveReport(context.Background(), owner, id, report); e != nil {
				t.Fatal(e)
			}
			for name, want := range map[string]string{"report.md": *sample.Markdown, "report.json": *sample.Document, "image.jpg": "owned synthetic upload"} {
				got, e := os.ReadFile(filepath.Join(directory, name))
				if e != nil || !bytes.Equal(got, []byte(want)) {
					t.Fatalf("%s differed: %v\ngot %s\nwant %s", name, e, got, want)
				}
			}
			for _, name := range []string{"report.md.tmp", "report.json.tmp"} {
				if _, e := os.Stat(filepath.Join(directory, name)); !os.IsNotExist(e) {
					t.Fatal("temporary report still present")
				}
			}
			canceled, cancel := context.WithCancel(context.Background())
			cancel()
			if e := files.SaveReport(canceled, owner, id, report); e != context.Canceled {
				t.Fatalf("canceled write: %v", e)
			}
		})
	}
}
