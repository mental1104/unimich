package photocodex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// fixtureAnalyzer 为t创建完全独立的合成模型home，mode由真实Go子进程读取；返回值由t回收，不访问认证文件。
func fixtureAnalyzer(t *testing.T, mode string) (*Analyzer, string) {
	t.Helper()
	home := t.TempDir()
	if e := os.WriteFile(filepath.Join(home, "mode"), []byte(mode), 0600); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	model := NewAnalyzer(context.Background(), AnalysisConfig{Home: home, Executable: executable, Model: "synthetic-model"})
	model.rpcTimeout = time.Second
	model.analysisTimeout = 500 * time.Millisecond
	t.Cleanup(model.Close)
	return model, home
}

// fixtureAnalysisRequest 生成固定合成请求；规范化函数只接受value字符串并剔除未知字段，拒绝时不回显模型正文。
func fixtureAnalysisRequest() AnalysisRequest {
	return AnalysisRequest{Prompt: "synthetic <prompt>", Images: []string{"/synthetic/original.jpg", "/synthetic/edited.jpg"}, Context: json.RawMessage(`{"source":"<neutral>","note":"合成资料"}`), Schema: ResultSchema{
		JSON:      json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"value":{"type":"string"}},"required":["value"],"additionalProperties":false}`),
		Normalize: normalizeFixtureResult,
	}}
}

// normalizeFixtureResult 校验raw的精确value字符串键，返回规范结果；不执行代码或接受缺失/null字段。
func normalizeFixtureResult(raw json.RawMessage) (json.RawMessage, error) {
	object, ok := jsonObject(raw)
	if !ok {
		return nil, errors.New("Invalid synthetic result")
	}
	value, e := optionalString(object, "value")
	if e != nil || value == nil {
		return nil, errors.New("Invalid synthetic result")
	}
	return domain.FutoJSON(struct {
		Value string `json:"value"`
	}{*value})
}

// readFixtureWire 在客户端关闭后读取专用home的JSONL轨迹，返回已解析消息；t负责失败断言，不读取其他目录。
func readFixtureWire(t *testing.T, home string) []fixtureMessage {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(home, "wire.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	var result []fixtureMessage
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var message fixtureMessage
		if json.Unmarshal([]byte(line), &message) != nil {
			t.Fatal("invalid fixture wire")
		}
		result = append(result, message)
	}
	return result
}

// TestAnalysisSuccessAndWire 验证早到通知、公开摘要分段、Map插入顺序、Schema、真实启动配置与临时线程回收。
func TestAnalysisSuccessAndWire(t *testing.T) {
	for _, mode := range []string{"basic", "events-before-ack"} {
		t.Run(mode, func(t *testing.T) {
			model, home := fixtureAnalyzer(t, mode)
			var summary strings.Builder
			result, e := model.Analyze(context.Background(), fixtureAnalysisRequest(), func(delta string) { summary.WriteString(delta) })
			if e != nil || string(result) != `{"value":"last"}` {
				t.Fatalf("analysis result differs: %s %v", result, e)
			}
			if summary.String() != "甲乙\n\n丙" {
				t.Fatal("private/foreign reasoning escaped or public summary boundaries differed")
			}
			model.Close()
			wire := readFixtureWire(t, home)
			var methods []string
			for _, message := range wire {
				methods = append(methods, message.Method)
				if message.Method == "turn/start" {
					var params struct {
						ThreadID          string
						Input             []analysisInput
						Summary           string
						OutputSchema      json.RawMessage
						AdditionalContext struct {
							PhotoEdit struct{ Kind, Name, Value string } `json:"photo_edit"`
						}
						ApprovalPolicy string
						SandboxPolicy  struct {
							Type          string
							NetworkAccess bool
						}
					}
					if json.Unmarshal(message.Params, &params) != nil || params.ThreadID != "thread-1" || params.Summary != "concise" || params.ApprovalPolicy != "never" || params.SandboxPolicy.Type != "readOnly" || params.SandboxPolicy.NetworkAccess {
						t.Fatal("unsafe or incompatible turn parameters")
					}
					if len(params.Input) != 3 || params.Input[0].Text == nil || *params.Input[0].Text != "synthetic <prompt>" || params.Input[1].Path == nil || *params.Input[1].Path != "/synthetic/original.jpg" {
						t.Fatal("image/text order differs")
					}
					if params.AdditionalContext.PhotoEdit.Kind != "untrusted" || params.AdditionalContext.PhotoEdit.Name != "photo_edit_input_v1" || params.AdditionalContext.PhotoEdit.Value != string(fixtureAnalysisRequest().Context) {
						t.Fatal("context trust/escaping changed")
					}
				}
			}
			if strings.Join(methods, ",") != "initialize,initialized,thread/start,turn/start,thread/unsubscribe" {
				t.Fatalf("thread lifecycle differs: %v", methods)
			}
			config, e := os.ReadFile(filepath.Join(home, "config.toml"))
			if e != nil || string(config) != dedicatedConfig {
				t.Fatal("dedicated config differs")
			}
			stat, e := os.Stat(filepath.Join(home, "config.toml"))
			if e != nil || stat.Mode().Perm() != 0600 {
				t.Fatal("private config permissions differ")
			}
		})
	}
}

// TestAnalysisFailureAndCleanup 验证完整终态/JSON/Schema/UTF-16上限及失败后回收，所有错误均不得包含原始模型详情。
func TestAnalysisFailureAndCleanup(t *testing.T) {
	for _, mode := range []string{"bad-thread", "bad-turn", "invalid-json", "invalid-result", "no-answer", "failed", "interrupted", "long-result", "long-unicode", "exit-turn", "silent-turn"} {
		t.Run(mode, func(t *testing.T) {
			model, home := fixtureAnalyzer(t, mode)
			if mode == "silent-turn" {
				model.analysisTimeout = 100 * time.Millisecond
			}
			_, e := model.Analyze(context.Background(), fixtureAnalysisRequest(), nil)
			if e == nil || strings.Contains(e.Error(), "synthetic private") {
				t.Fatal("failure missing or terminal details leaked")
			}
			model.Close()
			wire := readFixtureWire(t, home)
			var methods []string
			for _, message := range wire {
				methods = append(methods, message.Method)
			}
			if mode == "bad-turn" || mode == "silent-turn" {
				if !strings.Contains(strings.Join(methods, ","), "turn/interrupt,thread/unsubscribe") {
					t.Fatalf("missing interrupted cleanup: %v", methods)
				}
			}
		})
	}
	model, _ := fixtureAnalyzer(t, "valid-unicode")
	if _, e := model.Analyze(context.Background(), fixtureAnalysisRequest(), nil); e != nil {
		t.Fatal("valid UTF-16 result rejected by UTF-8 byte length")
	}
}

// TestAnalysisConfigurationAndShutdown 验证无效/既有配置不覆盖、惰性启动、无摘要请求及关闭后不重启。
func TestAnalysisConfigurationAndShutdown(t *testing.T) {
	model := NewAnalyzer(context.Background(), AnalysisConfig{Home: "relative"})
	defer model.Close()
	_, e := model.Analyze(context.Background(), fixtureAnalysisRequest(), nil)
	var fault *domain.Fault
	if !errors.As(e, &fault) || fault.Kind != domain.Unavailable || fault.Message != "IMMICH_PHOTO_COPILOT_HOME must be an absolute, dedicated directory" {
		t.Fatal("relative model HOME accepted")
	}
	model, home := fixtureAnalyzer(t, "basic")
	path := filepath.Join(home, "config.toml")
	const previous = "existing personal-style config\n"
	if e = os.WriteFile(path, []byte(previous), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = model.Analyze(context.Background(), fixtureAnalysisRequest(), nil); !errors.As(e, &fault) || fault.Message != "Photo Copilot HOME contains another configuration. Use a dedicated directory." {
		t.Fatal("existing config was reused")
	}
	preserved, e := os.ReadFile(path)
	if e != nil || string(preserved) != previous {
		t.Fatal("existing config overwritten")
	}
	if _, e = os.Stat(filepath.Join(home, "starts")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("process started with incompatible config")
	}
	model, home = fixtureAnalyzer(t, "basic")
	if _, e = os.Stat(filepath.Join(home, "config.toml")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("model started eagerly")
	}
	request := fixtureAnalysisRequest()
	request.Prompt = ""
	request.Images = []string{""}
	if _, e = model.Analyze(context.Background(), request, nil); e != nil {
		t.Fatal(e)
	}
	model.Close()
	for _, message := range readFixtureWire(t, home) {
		if message.Method == "turn/start" {
			var params map[string]json.RawMessage
			_ = json.Unmarshal(message.Params, &params)
			if _, ok := params["summary"]; ok {
				t.Fatal("summary requested without callback")
			}
			var input []map[string]json.RawMessage
			_ = json.Unmarshal(params["input"], &input)
			if string(input[0]["text"]) != `""` || string(input[1]["path"]) != `""` {
				t.Fatal("empty text/path omitted")
			}
		}
	}
	if _, e = model.Analyze(context.Background(), fixtureAnalysisRequest(), nil); !errors.Is(e, context.Canceled) {
		t.Fatal("closed analyzer restarted")
	}
}

// TestAnalysisConcurrentShutdown 在真实子进程中等待分析启动再关闭，并重放惰性启动/关闭竞态；所有自有进程必须被Wait回收。
func TestAnalysisConcurrentShutdown(t *testing.T) {
	model, _ := fixtureAnalyzer(t, "silent-turn")
	started := make(chan struct{}, 3)
	result := make(chan error, 1)
	go func() {
		_, e := model.Analyze(context.Background(), fixtureAnalysisRequest(), func(string) {
			select {
			case started <- struct{}{}:
			default:
			}
		})
		result <- e
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("analysis did not reach running state")
	}
	model.Close()
	select {
	case e := <-result:
		if e == nil {
			t.Fatal("closed running analysis succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("analysis retained after shutdown")
	}
	for range 12 {
		candidate, _ := fixtureAnalyzer(t, "basic")
		finished := make(chan struct{})
		go func() { _, _ = candidate.Analyze(context.Background(), fixtureAnalysisRequest(), nil); close(finished) }()
		candidate.Close()
		select {
		case <-finished:
		case <-time.After(2 * time.Second):
			t.Fatal("lazy startup survived shutdown")
		}
		candidate.mu.Lock()
		client := candidate.client
		candidate.mu.Unlock()
		if client != nil {
			client.mu.Lock()
			retained := len(client.owned) != 0 || !client.terminated
			client.mu.Unlock()
			if retained {
				t.Fatal("retired model process survived shutdown")
			}
		}
	}
}
