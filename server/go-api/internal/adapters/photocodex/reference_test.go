package photocodex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// originalProtocolReference 是实际冻结TS服务生成的参照，不由Go实现反推期望。
type originalProtocolReference struct {
	Kind     string          `json:"kind"`
	Schema   json.RawMessage `json:"schema"`
	Outcomes []struct {
		Mode         string          `json:"mode"`
		Accepted     bool            `json:"accepted"`
		ResultSHA256 *string         `json:"resultSHA256"`
		Summary      []string        `json:"summary"`
		FixedError   *string         `json:"fixedError"`
		Wire         json.RawMessage `json:"wire"`
	} `json:"outcomes"`
	Notifications []struct {
		Label      string          `json:"label"`
		Input      json.RawMessage `json:"input"`
		Accepted   bool            `json:"accepted"`
		Normalized json.RawMessage `json:"normalized"`
	} `json:"notifications"`
}

// originalReference 为t读取固定源快照，数量不完整时失败；不连接网络、模型或数据库。
func originalReference(t *testing.T) originalProtocolReference {
	t.Helper()
	raw, e := os.ReadFile("testdata/original-protocol-reference.json")
	if e != nil {
		t.Fatal(e)
	}
	var reference originalProtocolReference
	if json.Unmarshal(raw, &reference) != nil || reference.Kind != "original_photo_codex_protocol_reference" || len(reference.Outcomes) != 16 || len(reference.Notifications) < 90 {
		t.Fatal("incomplete original protocol reference")
	}
	return reference
}

// TestOriginalNotificationReference 对照原Zod的实际接受/拒绝、未知字段剔除及完整规范化通知。
func TestOriginalNotificationReference(t *testing.T) {
	for _, sample := range originalReference(t).Notifications {
		t.Run(sample.Label, func(t *testing.T) {
			var input map[string]json.RawMessage
			_ = json.Unmarshal(sample.Input, &input)
			actual, accepted := decodeNotification(input)
			if accepted != sample.Accepted {
				t.Fatalf("notification acceptance differs: got=%v want=%v", accepted, sample.Accepted)
			}
			if !accepted {
				return
			}
			raw, e := json.Marshal(actual)
			if e != nil {
				t.Fatal(e)
			}
			var got, want any
			_ = json.Unmarshal(raw, &got)
			_ = json.Unmarshal(sample.Normalized, &want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("normalized notification differs: got=%s want=%s", raw, sample.Normalized)
			}
		})
	}
}

// TestOriginalAnalysisReference 使用同一合成stdio行为重放原服务16例；只规范化经归属验证的专用workspace。
func TestOriginalAnalysisReference(t *testing.T) {
	reference := originalReference(t)
	for _, sample := range reference.Outcomes {
		t.Run(sample.Mode, func(t *testing.T) {
			model, home := fixtureAnalyzer(t, sample.Mode)
			model.analysisTimeout = 2 * time.Second
			if sample.Mode == "silent-turn" {
				model.analysisTimeout = 100 * time.Millisecond
			}
			request := fixtureAnalysisRequest()
			request.Schema.JSON = reference.Schema
			if sample.Mode == "empty-input" {
				request.Prompt = ""
				request.Images = []string{""}
			}
			summary := make([]string, 0)
			var callback func(string)
			if sample.Mode != "no-summary" {
				callback = func(delta string) { summary = append(summary, delta) }
			}
			result, e := model.Analyze(context.Background(), request, callback)
			if (e == nil) != sample.Accepted {
				t.Fatalf("analysis acceptance differs: %v", e)
			}
			if e == nil {
				sum := sha256.Sum256(result)
				if sample.ResultSHA256 == nil || fmt.Sprintf("%x", sum) != *sample.ResultSHA256 {
					t.Fatal("normalized final JSON bytes differ")
				}
			}
			if !reflect.DeepEqual(summary, sample.Summary) {
				t.Fatal("public summary events differ")
			}
			var fixedError *string
			if e != nil {
				message := e.Error()
				switch message {
				case "Photo analysis timed out", "Photo analysis result is too long", "Codex did not return a complete photo analysis", "Unsupported Codex protocol response":
					fixedError = &message
				default:
					if strings.Contains(message, "disconnected") {
						message = "disconnected"
						fixedError = &message
					}
				}
			}
			if !reflect.DeepEqual(fixedError, sample.FixedError) {
				t.Fatalf("fixed analysis error differs: %v", e)
			}
			model.Close()
			raw, e := os.ReadFile(filepath.Join(home, "wire.jsonl"))
			if e != nil {
				t.Fatal(e)
			}
			wire := make([]map[string]json.RawMessage, 0)
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				var message map[string]json.RawMessage
				if json.Unmarshal([]byte(line), &message) != nil {
					t.Fatal("invalid actual protocol frame")
				}
				if string(message["method"]) == `"thread/start"` {
					var params map[string]json.RawMessage
					_ = json.Unmarshal(message["params"], &params)
					var cwd string
					_ = json.Unmarshal(params["cwd"], &cwd)
					if cwd != filepath.Join(home, "workspace") {
						t.Fatal("workspace scope differs")
					}
					params["cwd"] = json.RawMessage(`"<dedicated-home>/workspace"`)
					message["params"], _ = json.Marshal(params)
				}
				wire = append(wire, message)
			}
			encoded, _ := json.Marshal(wire)
			var actual, expected any
			_ = json.Unmarshal(encoded, &actual)
			_ = json.Unmarshal(sample.Wire, &expected)
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("full sent wire differs: got=%s want=%s", encoded, sample.Wire)
			}
		})
	}
}
