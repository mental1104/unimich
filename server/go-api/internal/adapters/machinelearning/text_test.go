package machinelearning

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixtureText 为 language 生成独立指针；nil 与空字符串的请求语义仍由调用方决定。
func fixtureText(value string) *string { return &value }

// TestTextEncodingMultipartScope 用实际 HTTP 检查两项表单、相对路径以及未提供/空/中文语言的区别。
func TestTextEncodingMultipartScope(t *testing.T) {
	for _, language := range []*string{nil, fixtureText(""), fixtureText("zh")} {
		var entries map[string]any
		var gotText, gotPath string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			if r.Method != "POST" {
				t.Errorf("method %s", r.Method)
			}
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			gotText = r.FormValue("text")
			if e := json.Unmarshal([]byte(r.FormValue("entries")), &entries); e != nil {
				t.Error(e)
			}
			if len(r.MultipartForm.File) != 0 || len(r.MultipartForm.Value) != 2 {
				t.Error("unexpected multipart fields")
			}
			_, _ = io.WriteString(w, `{"clip":"[1,0]"}`)
		}))
		encoder := NewTextEncoder(context.Background(), nil)
		if e := encoder.Configure(domain.MachineLearningEndpoints{URLs: []string{server.URL + "/base/"}}); e != nil {
			t.Fatal(e)
		}
		text := "<1970> 雪\u2028literal\\u2028\na\rb\r\nc"
		got, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{Query: text, ModelName: "1970", Language: language})
		encoder.Close()
		server.Close()
		if e != nil || got != "[1,0]" {
			t.Fatalf("result %q error %v", got, e)
		}
		options := map[string]any{}
		if language != nil {
			options["language"] = *language
		}
		want := map[string]any{"clip": map[string]any{"textual": map[string]any{"modelName": "1970", "options": options}}}
		if !reflect.DeepEqual(entries, want) || gotText != "<1970> 雪\u2028literal\\u2028\r\na\r\nb\r\nc" || gotPath != "/base/predict" {
			t.Fatalf("unexpected protocol %v path %s text %q", entries, gotPath, gotText)
		}
	}
}

// TestTextEncodingFailover 使用 HTTP 状态、截断正文和非法 JSON 故障，核对各端点的实际访问顺序。
func TestTextEncodingFailover(t *testing.T) {
	for _, kind := range []string{"status", "truncated", "invalid-json"} {
		t.Run(kind, func(t *testing.T) {
			var order []string
			var mu sync.Mutex
			bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				order = append(order, "bad")
				mu.Unlock()
				switch kind {
				case "status":
					http.Error(w, "unavailable", 503)
				case "truncated":
					w.Header().Set("Content-Length", "1000")
					_, _ = io.WriteString(w, `{"clip":"[0,1]"}`)
				case "invalid-json":
					_, _ = io.WriteString(w, `{"clip":`)
				}
			}))
			defer bad.Close()
			good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				order = append(order, "good")
				mu.Unlock()
				_, _ = io.WriteString(w, `{"clip":"[1,0]"}`)
			}))
			defer good.Close()
			encoder := NewTextEncoder(context.Background(), nil)
			defer encoder.Close()
			_ = encoder.Configure(domain.MachineLearningEndpoints{URLs: []string{bad.URL, good.URL}})
			got, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{ModelName: "1970", Query: "snow"})
			if e != nil || got != "[1,0]" {
				t.Fatalf("result %q error %v", got, e)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(order, []string{"bad", "good"}) {
				t.Fatalf("order %v", order)
			}
		})
	}
}

// TestTextEncodingSuccessfulMalformedClip 核对有效 JSON 缺失字符串 clip 时不对另一模型服务重复预测。
func TestTextEncodingSuccessfulMalformedClip(t *testing.T) {
	for _, payload := range []string{`{}`, `null`, `{"clip":null}`, `{"clip":123}`} {
		t.Run(payload, func(t *testing.T) {
			nextCalls := 0
			bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, payload) }))
			defer bad.Close()
			good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalls++
				_, _ = io.WriteString(w, `{"clip":"[1,0]"}`)
			}))
			defer good.Close()
			encoder := NewTextEncoder(context.Background(), nil)
			defer encoder.Close()
			_ = encoder.Configure(domain.MachineLearningEndpoints{URLs: []string{bad.URL, good.URL}})
			_, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{})
			if e == nil || nextCalls != 0 {
				t.Fatalf("error %v subsequent requests %d", e, nextCalls)
			}
		})
	}
}

// TestTextEncodingHealthPreference 通过真实 ping 设置状态，验证健康优先、关闭检查后的配置顺序及配置切片所有权。
func TestTextEncodingHealthPreference(t *testing.T) {
	var mu sync.Mutex
	var order []string
	// makeServer 创建只对健康探测区分状态的服务；预测记录名字，证明真实顺序。
	makeServer := func(name string, ping int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/ping") {
				w.WriteHeader(ping)
				return
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			_, _ = io.WriteString(w, `{"clip":"[1,0]"}`)
		}))
	}
	bad, good := makeServer("bad", 503), makeServer("good", 200)
	defer bad.Close()
	defer good.Close()
	encoder := NewTextEncoder(context.Background(), nil)
	defer encoder.Close()
	settings := domain.MachineLearningEndpoints{Enabled: true, URLs: []string{bad.URL + "/base", good.URL + "/base"}, AvailabilityEnabled: true, Interval: time.Hour, Timeout: time.Second}
	if e := encoder.Configure(settings); e != nil {
		t.Fatal(e)
	}
	end := time.Now().Add(3 * time.Second)
	for {
		encoder.mu.RLock()
		_, badSeen := encoder.healthy[bad.URL+"/base"]
		ready := encoder.healthy[good.URL+"/base"] && badSeen
		encoder.mu.RUnlock()
		if ready {
			break
		}
		if time.Now().After(end) {
			t.Fatal("health checks not observed")
		}
		time.Sleep(time.Millisecond)
	}
	settings.URLs[0] = "invalid"
	if _, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{}); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	if !reflect.DeepEqual(order, []string{"good"}) {
		t.Fatalf("order %v", order)
	}
	order = nil
	mu.Unlock()
	settings.URLs = []string{bad.URL, good.URL}
	settings.AvailabilityEnabled = false
	_ = encoder.Configure(settings)
	if _, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{}); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(order, []string{"bad"}) {
		t.Fatalf("disabled-check order %v", order)
	}
}

// TestTextEncodingDuplicateAndClose 核对重复端点不去重、未配置错误以及关闭时取消在途探测。
func TestTextEncodingDuplicateAndClose(t *testing.T) {
	encoder := NewTextEncoder(context.Background(), nil)
	if _, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{}); e == nil || !strings.Contains(e.Error(), "not been setup") {
		t.Fatalf("unconfigured error %v", e)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "first", 503)
			return
		}
		_, _ = io.WriteString(w, `{"clip":"[1,0]"}`)
	}))
	defer server.Close()
	_ = encoder.Configure(domain.MachineLearningEndpoints{URLs: []string{server.URL, server.URL}})
	if _, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{}); e != nil || calls != 2 {
		t.Fatalf("calls %d error %v", calls, e)
	}
	started, stopped := make(chan struct{}), make(chan struct{})
	pending := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(stopped) }))
	defer pending.Close()
	_ = encoder.Configure(domain.MachineLearningEndpoints{Enabled: true, URLs: []string{pending.URL}, AvailabilityEnabled: true, Interval: time.Hour, Timeout: time.Hour})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("health check did not start")
	}
	encoder.Close()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("health check did not cancel")
	}
	if e := encoder.Configure(domain.MachineLearningEndpoints{}); e == nil {
		t.Fatal("configured closed encoder")
	}
	if _, e := encoder.EncodeText(context.Background(), domain.TextEncodingRequest{}); e == nil {
		t.Fatal("encoded after Close")
	}
}

// TestTextEncodingCancellation 确认正文读取受 ctx 限制，取消后不会进入另一个端点。
func TestTextEncodingCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `{"clip":`)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	nextCalls := 0
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalls++
		_, _ = io.WriteString(w, `{"clip":"[1,0]"}`)
	}))
	defer next.Close()
	encoder := NewTextEncoder(context.Background(), nil)
	defer encoder.Close()
	_ = encoder.Configure(domain.MachineLearningEndpoints{URLs: []string{server.URL, next.URL}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	// 编码请求和取消观察使用同一结果 channel，超时不重新发送模型请求。
	go func() { _, e := encoder.EncodeText(ctx, domain.TextEncodingRequest{}); done <- e }()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("prediction did not start")
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("cancellation ignored")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("prediction did not cancel")
	}
	if nextCalls != 0 {
		t.Fatal("retried cancelled prediction")
	}
}
