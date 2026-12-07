package observability

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// captureLogger 在当前测试中接管默认日志；返回函数恢复原 logger，测试不得并行改变全局状态。
func captureLogger(t *testing.T, b *bytes.Buffer, level slog.Level) {
	t.Helper()
	old := slog.Default()
	slog.SetDefault(slog.New(NewHandler(b, "text", false, level)))
	t.Cleanup(func() { slog.SetDefault(old) })
}

// TestTextJSONAndLevels 验证普通文本格式、源码位置、可选 JSON 与动态级别过滤，而非只检查调用次数。
func TestTextJSONAndLevels(t *testing.T) {
	var b bytes.Buffer
	var level slog.LevelVar
	level.Set(slog.LevelInfo)
	logger := slog.New(NewHandler(&b, "text", false, &level))
	logger.Debug("hidden")
	logger.Info("test message", "count", 3)
	line := b.String()
	for _, part := range []string{" | INFO", "pid=", "logging_test.go:", "TestTextJSONAndLevels", "test message", "count=3"} {
		if !strings.Contains(line, part) {
			t.Fatalf("Missing log field: %s", part)
		}
	}
	if strings.Contains(line, "hidden") || strings.Contains(line, "\x1b[") {
		t.Fatal("Unexpected default verbosity or ANSI")
	}
	b.Reset()
	level.Set(slog.LevelError)
	logger.Warn("hidden")
	logger.Error("visible")
	if strings.Contains(b.String(), "hidden") || !strings.Contains(b.String(), "visible") {
		t.Fatal("Dynamic threshold failed")
	}
	b.Reset()
	slog.New(NewHandler(&b, "json", true, slog.LevelInfo)).Info("json message")
	var data map[string]any
	if json.Unmarshal(b.Bytes(), &data) != nil || data["msg"] != "json message" || data["pid"] == nil || data["source"] == nil || strings.Contains(b.String(), "\x1b[") {
		t.Fatal("Invalid JSON log or source metadata")
	}
}

// TestConcurrentDerivedLoggers 不同函数和分组并发写入仍各占一行，防止普通文本被交错破坏。
func TestConcurrentDerivedLoggers(t *testing.T) {
	var b bytes.Buffer
	l := slog.New(NewHandler(&b, "text", false, slog.LevelInfo))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				l.WithGroup("worker").With("n", n).Info("atomic log", "j", j)
			}
		}(i)
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 160 {
		t.Fatal("Concurrent logs lost or split")
	}
	for _, line := range lines {
		if strings.Count(line, "atomic log") != 1 || !strings.Contains(line, "worker.n=") {
			t.Fatal("Derived logs interleaved")
		}
	}
}

// TestHTTPFailureCorrelation 真实 Chi 模板、响应编号、原始 PG 错误和正常响应保持一致；请求凭据与参数不输出。
func TestHTTPFailureCorrelation(t *testing.T) {
	var b bytes.Buffer
	captureLogger(t, &b, slog.LevelInfo)
	router := chi.NewRouter()
	router.Use(RouteTemplate)
	router.Get("/api/assets/{id}", func(w http.ResponseWriter, r *http.Request) {
		RecordError(r.Context(), &pgconn.PgError{Code: "42501", Message: "permission denied for table asset", TableName: "asset"})
		RecordHTTPError(w, io.ErrUnexpectedEOF)
		w.WriteHeader(500)
		_, _ = io.WriteString(w, `{"message":"Internal server error"}`)
	})
	req := httptest.NewRequest("GET", "/api/assets/private-id?apiKey=never-log-this", nil)
	req.Header.Set("Authorization", "Bearer private-token")
	req.Header.Set("X-Request-ID", "proof-1970")
	response := httptest.NewRecorder()
	HTTP(router).ServeHTTP(response, req)
	if response.Code != 500 || response.Body.String() != `{"message":"Internal server error"}` || response.Header().Get("X-Request-ID") != "proof-1970" {
		t.Fatal("HTTP contract or response correlation changed")
	}
	for _, v := range []string{"proof-1970", "/api/assets/{id}", "status=500", "duration_ms=", "permission denied", "sqlstate=42501"} {
		if !strings.Contains(b.String(), v) {
			t.Fatalf("Missing diagnostic field: %s", v)
		}
	}
	for _, v := range []string{"never-log-this", "private-token", "private-id"} {
		if strings.Contains(b.String(), v) {
			t.Fatal("Request credential, raw path or query was logged")
		}
	}
}

// TestHealthyPingQuietAndStreaming 健康探针不刷屏，Flush 和普通响应体不被观测层缓冲或截断。
func TestHealthyPingQuietAndStreaming(t *testing.T) {
	var b bytes.Buffer
	captureLogger(t, &b, slog.LevelDebug)
	handler := HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "second")
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/server/ping", nil))
	if b.Len() != 0 || rec.Body.String() != "firstsecond" || !rec.Flushed {
		t.Fatal("Healthy ping emitted log or streaming changed")
	}
}

// TestHijackPreserved 使用真实 TCP 升级连接，避免仅用 mock 断言接口存在。
func TestHijackPreserved(t *testing.T) {
	var b bytes.Buffer
	captureLogger(t, &b, slog.LevelInfo)
	done := make(chan struct{})
	server := httptest.NewServer(HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		c, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer c.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: upgrade\r\nUpgrade: proof\r\n\r\nhello")
		_ = rw.Flush()
	})))
	defer server.Close()
	c, e := net.DialTimeout("tcp", strings.TrimPrefix(server.URL, "http://"), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(c, "GET /api/socket.io HTTP/1.1\r\nHost: localhost\r\nConnection: upgrade\r\nUpgrade: proof\r\n\r\n")
	response, e := http.ReadResponse(bufio.NewReader(c), nil)
	if e != nil || response.StatusCode != 101 {
		t.Fatal("Protocol upgrade lost")
	}
	<-done
}

// TestQueryTracerPreservesContext 验证数据库根因保留关联编号，日志不输出 SQL 参数。
func TestQueryTracerPreservesContext(t *testing.T) {
	var b bytes.Buffer
	captureLogger(t, &b, slog.LevelDebug)
	ctx := context.WithValue(context.Background(), requestKey{}, &requestState{id: "database-proof"})
	tracer := QueryTracer{}
	ctx = tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "-- name: GetOwnedAsset :one\nSELECT * FROM asset WHERE id=$1", Args: []any{"hidden-parameter"}})
	tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: &pgconn.PgError{Code: "42501", Message: "permission denied"}})
	if !strings.Contains(b.String(), "database-proof") || !strings.Contains(b.String(), "GetOwnedAsset") || strings.Contains(b.String(), "hidden-parameter") {
		t.Fatal("Database context or input boundary failed")
	}
}

// TestSlowHTTPAndLongPollLevels 慢 API 记 WARN，正常长轮询不因连接持续时间产生误报。
func TestSlowHTTPAndLongPollLevels(t *testing.T) {
	var b bytes.Buffer
	captureLogger(t, &b, slog.LevelInfo)
	handler := HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(1100 * time.Millisecond); w.WriteHeader(200) }))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/users/me", nil))
	if !strings.Contains(b.String(), " | WARN") {
		t.Fatal("Slow HTTP request missing warning")
	}
	b.Reset()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/socket.io/?transport=polling", nil))
	if strings.Contains(b.String(), " | WARN") || !strings.Contains(b.String(), " | INFO") {
		t.Fatal("Long polling was incorrectly classified as slow")
	}
}
