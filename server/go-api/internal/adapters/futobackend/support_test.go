package futobackend

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSupportActualGzipAndTokenRefresh 通过实际 HTTP 接收端验证 gzip/最终批次、401 后刷新及稳定 seq；不使用真实云或凭据。
func TestSupportActualGzipAndTokenRefresh(t *testing.T) {
	var mutex sync.Mutex
	uploads, refreshes := 0, 0
	var content string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mutex.Lock()
		defer mutex.Unlock()
		if r.URL.Path == "/api/support-logs/sessions/owned1970/token" {
			refreshes++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"token":"refreshed1970","expiresAt":"2099-01-01T00:00:00Z"}`)
			return
		}
		if r.URL.Path != "/upload" {
			t.Error("Unexpected path")
			w.WriteHeader(404)
			return
		}
		uploads++
		if uploads == 1 {
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("Authorization") != "Bearer refreshed1970" || r.Header.Get("X-Batch-Seq") != "0" || r.Header.Get("X-Batch-Final") != "true" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("Invalid actual batch headers")
		}
		zip, e := gzip.NewReader(r.Body)
		if e != nil {
			t.Error(e)
			return
		}
		raw, e := io.ReadAll(zip)
		_ = zip.Close()
		if e != nil {
			t.Error(e)
		}
		content = string(raw)
		w.WriteHeader(204)
	}))
	defer server.Close()
	client := &Client{ctx: context.Background(), http: server.Client()}
	run, cancel := context.WithCancel(context.Background())
	defer cancel()
	base, _ := json.Marshal(server.URL)
	s := &supportShipper{client: client, config: domain.FutoBackendConfiguration{Type: "yucca", URL: base}, id: "owned1970", endpoint: server.URL + "/upload", credentials: supportCredentials{"initial1970", time.Now().Add(time.Hour)}, includePaths: false, redactor: supportRedactor{[]byte("synthetic1970")}, ctx: run, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go s.loop()
	s.Push(domain.FutoSupportLine{Time: "1970-01-01T00:00:00.000Z", Stream: "stdout", Command: "backup", Message: `{"item":"/data/synthetic1970/a.jpg"}`}, false)
	id, dropped := s.Finish()
	if id != "owned1970" || dropped != 0 {
		t.Fatal("Upload did not finish")
	}
	mutex.Lock()
	defer mutex.Unlock()
	if uploads != 2 || refreshes != 1 {
		t.Fatal("Refresh or retry count incorrect")
	}
	if strings.Contains(content, "/data/synthetic1970") || !strings.Contains(content, "path:") {
		t.Fatal("Cloud path redaction failed")
	}
}

// TestSupportPermanentRejectAndBufferReserve 真实 400 不重试该批次；essential 保留区可接收无法进入 expendable 分道的记录。
func TestSupportPermanentRejectAndBufferReserve(t *testing.T) {
	var mutex sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mutex.Lock()
		calls++
		mutex.Unlock()
		w.WriteHeader(400)
	}))
	defer server.Close()
	run, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &supportShipper{client: &Client{http: server.Client()}, endpoint: server.URL, id: "owned1970", credentials: supportCredentials{"synthetic1970", time.Now().Add(time.Hour)}, includePaths: true, ctx: run, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	s.buffered = 64 * 1024 * 1024
	s.Push(domain.FutoSupportLine{Message: "discard1970"}, true)
	s.Push(domain.FutoSupportLine{Message: "essential1970"}, false)
	s.mutex.Lock()
	if s.dropped != 1 || s.current[0].lines != 1 || s.current[1].lines != 0 {
		t.Fatal("Essential reserve changed")
	}
	s.buffered = len(s.current[0].data)
	s.mutex.Unlock()
	go s.loop()
	_, dropped := s.Finish()
	if dropped != 2 {
		t.Fatal("Rejected rows not counted")
	}
	mutex.Lock()
	defer mutex.Unlock()
	if calls != 2 {
		t.Fatal("Permanent rejection was retried rather than followed by empty final")
	}
}

// TestSupportPathRedactionFields 验证同会话稳定摘要、扩展名限制及本地文本中的错误后缀保留。
func TestSupportPathRedactionFields(t *testing.T) {
	r := supportRedactor{[]byte("synthetic1970")}
	one := r.placeholder("/data/a.jpg")
	if one != r.placeholder("/data/a.jpg") || !strings.HasSuffix(one, ".jpg>") {
		t.Fatal("Unstable path token")
	}
	if strings.Contains(r.placeholder("/data/.hidden"), ".hidden") {
		t.Fatal("Dotfile extension leaked")
	}
	out := r.line(`{"item":"/data/a.jpg","current_files":["/data/b.jpg"],"error":{"message":"open /data/a.jpg: unavailable"}}`)
	if strings.Contains(out, "/data/") || !strings.Contains(out, ": unavailable") {
		t.Fatal("JSON path redaction changed")
	}
}
