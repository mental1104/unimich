package observability

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestHTTPDisconnectClassification 确认取消/请求体中断降级日志，但真实服务故障不被掩盖，原HTTP封套不变。
func TestHTTPDisconnectClassification(t *testing.T) {
	for _, test := range []struct {
		name           string
		err            error
		cancel, body   bool
		level, outcome string
	}{
		{"client-cancel", fmt.Errorf("query: %w", context.Canceled), true, false, "INFO", "request_canceled"},
		{"internal-cancel", context.Canceled, false, false, "ERROR", ""},
		{"real-database-error", &pgconn.PgError{Code: "42501", Message: "permission denied"}, true, false, "ERROR", ""},
		{"broken-request-body", io.ErrUnexpectedEOF, false, true, "WARN", "incomplete_request_body"},
		{"internal-truncated-file", io.ErrUnexpectedEOF, false, false, "ERROR", ""},
		{"canceled-body", io.ErrUnexpectedEOF, true, true, "INFO", "request_canceled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var log bytes.Buffer
			captureLogger(t, &log, slog.LevelDebug)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request := httptest.NewRequest(http.MethodPost, "/api/assets", nil).WithContext(ctx)
			if test.body {
				request.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			handler := HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.body {
					_, _ = io.ReadAll(r.Body)
				}
				if test.cancel {
					cancel()
				}
				RecordError(r.Context(), test.err)
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"message":"Internal server error"}`)
			}))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != 500 || response.Body.String() != `{"message":"Internal server error"}` {
				t.Fatal("HTTP response contract changed")
			}
			line := log.String()
			if !strings.Contains(line, " | "+test.level) || !strings.Contains(line, "status=500") {
				t.Fatalf("Unexpected severity or status: %s", line)
			}
			if test.outcome == "" {
				if strings.Contains(line, "outcome=") {
					t.Fatal("Internal failure was misclassified")
				}
			} else if !strings.Contains(line, "outcome="+test.outcome) {
				t.Fatalf("Missing disconnect classification: %s", line)
			}
		})
	}
}

// TestHTTPPeerDisconnect 使用真实TCP断连触发net/http请求取消，确认不把关闭页面记成服务端ERROR。
func TestHTTPPeerDisconnect(t *testing.T) {
	var log bytes.Buffer
	captureLogger(t, &log, slog.LevelDebug)
	started, done := make(chan struct{}), make(chan struct{})
	handler := HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		RecordError(r.Context(), r.Context().Err())
		w.WriteHeader(500)
	}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r); close(done) }))
	defer server.Close()
	connection, err := net.DialTimeout("tcp", strings.TrimPrefix(server.URL, "http://"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if _, err = io.WriteString(connection, "GET /api/assets HTTP/1.1\r\nHost: fixture\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Request did not reach server")
	}
	_ = connection.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Peer disconnect did not cancel request")
	}
	if !strings.Contains(log.String(), "HTTP request canceled") || strings.Contains(log.String(), " | ERROR") {
		t.Fatalf("Peer disconnect reported as server failure: %s", log.String())
	}
}
