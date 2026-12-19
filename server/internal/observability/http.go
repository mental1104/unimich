package observability

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgconn"
)

type requestKey struct{}

// requestState 拥有一次 HTTP 请求的关联 ID、固定路由和首个原始错误；不保存用户输入。
type requestState struct {
	id      string
	mutex   sync.Mutex
	route   string
	err     error
	bodyErr error
}

// requestBody 透传原请求体，只记录底层读取失败；关闭责任仍由net/http及原处理器持有。
// 独立标记请求流错误，避免把内部文件/上游服务的unexpected EOF误判为客户端上传中断。
type requestBody struct {
	io.ReadCloser
	state *requestState
}

// Read 透传字节数和错误，不预读或缓冲；正常EOF不是失败，不改变流式上传及其清理路径。
func (b *requestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.state.mutex.Lock()
		if b.state.bodyErr == nil {
			b.state.bodyErr = err
		}
		b.state.mutex.Unlock()
	}
	return n, err
}

var requestSequence atomic.Uint64
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// RequestID 从 ctx 读取稳定关联编号；后台任务返回空值，不伪造协程 ID。
func RequestID(ctx context.Context) string {
	if s, ok := ctx.Value(requestKey{}).(*requestState); ok {
		return s.id
	}
	return ""
}

// RecordError 保存第一个真实错误，使控制器映射为兼容响应之后仍可诊断原始失败。
func RecordError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	if s, ok := ctx.Value(requestKey{}).(*requestState); ok {
		s.mutex.Lock()
		if s.err == nil {
			s.err = err
		}
		s.mutex.Unlock()
	}
}

// RouteTemplate 从已匹配的 Chi 上下文提取路由模板；不记录搜索参数、分享密钥或原始 URL。
func RouteTemplate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if s, ok := r.Context().Value(requestKey{}).(*requestState); ok {
				s.mutex.Lock()
				if pattern := chi.RouteContext(r.Context()).RoutePattern(); pattern != "" {
					s.route = pattern
				}
				s.mutex.Unlock()
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// responseWriter 保留 streaming、ReaderFrom、HTTP/2 Push 与 WebSocket Hijack，避免观测改变文件及长连接行为。
type responseWriter struct {
	middleware.WrapResponseWriter
	state    *requestState
	hijacked bool
}

// Unwrap 让 ResponseController 继续访问原始 writer。
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.WrapResponseWriter }

// Flush 不缓冲分片或同步流；错误交由原连接处理。
func (w *responseWriter) Flush() { _ = http.NewResponseController(w.WrapResponseWriter).Flush() }

// Hijack 保留原升级连接；成功时用 101 记账，不重写网络响应。
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, b, e := http.NewResponseController(w.WrapResponseWriter).Hijack()
	if e == nil {
		w.hijacked = true
	}
	return c, b, e
}

// ReadFrom 保留大文件复制能力，不保留媒体内容。
func (w *responseWriter) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(w.WrapResponseWriter, r)
}

// Push 保留 HTTP/2 的可选接口，不支持时返回标准错误。
func (w *responseWriter) Push(target string, opts *http.PushOptions) error {
	if p, ok := w.WrapResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

// RecordHTTPError 沿标准 Unwrap 链记录公共错误出口的原因；测试或未装配观测时无副作用。
func RecordHTTPError(w http.ResponseWriter, err error) {
	for w != nil {
		if v, ok := w.(*responseWriter); ok {
			RecordError(context.WithValue(context.Background(), requestKey{}, v.state), err)
			return
		}
		v, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return
		}
		w = v.Unwrap()
	}
}

// ErrorAttrs 输出错误种类、消息与 PostgreSQL 诊断代码；URL 错误不包含带认证参数的原 URL。
func ErrorAttrs(err error) []slog.Attr {
	if err == nil {
		return nil
	}
	var u *url.Error
	if errors.As(err, &u) && u.Err != nil {
		err = u.Err
	}
	attrs := []slog.Attr{slog.String("error_type", reflect.TypeOf(err).String())}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		attrs = append(attrs, slog.String("error", pg.Message), slog.String("sqlstate", pg.Code))
		if pg.TableName != "" {
			attrs = append(attrs, slog.String("table", pg.TableName))
		}
		if pg.ConstraintName != "" {
			attrs = append(attrs, slog.String("constraint", pg.ConstraintName))
		}
		return attrs
	}
	return append(attrs, slog.String("error", err.Error()))
}

// HTTP 为所有入口关联请求与响应，健康 ping 成功静默、静态资源 DEBUG，正常 API INFO、慢请求 WARN、5xx ERROR。
// 慢阈值为一秒；流式/升级连接不按持续时间误判。panic 记录后交给原 net/http 恢复，不改变原响应协议。
// 已确认请求取消记INFO，请求体提前结束记WARN；保留尝试写入的真实状态码，不能伪造499或掩盖其他内部错误。
func HTTP(next http.Handler) http.Handler {
	return observeHTTP(next, nil)
}

func observeHTTP(next http.Handler, metrics *httpMetrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID.MatchString(id) {
			var raw [12]byte
			if _, e := rand.Read(raw[:]); e == nil {
				id = hex.EncodeToString(raw[:])
			} else {
				id = fmt.Sprintf("%x-%x", time.Now().UnixNano(), requestSequence.Add(1))
			}
		}
		state := &requestState{id: id, route: "unmatched"}
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &requestBody{ReadCloser: r.Body, state: state}
		}
		if strings.HasPrefix(r.URL.Path, "/api/socket.io") {
			state.route = "/api/socket.io"
		}
		if strings.HasPrefix(r.URL.Path, "/api/futo-backups/socket.io") {
			state.route = "/api/futo-backups/socket.io"
		}
		ctx := context.WithValue(r.Context(), requestKey{}, state)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", id)
		wrapped := &responseWriter{WrapResponseWriter: middleware.NewWrapResponseWriter(w, r.ProtoMajor), state: state}
		start := time.Now()
		defer func() {
			panicValue := recover()
			status := wrapped.Status()
			if status == 0 {
				status = 200
			}
			if wrapped.hijacked {
				status = 101
			}
			if panicValue != nil {
				status = 500
				RecordError(ctx, fmt.Errorf("HTTP handler panic (%T)", panicValue))
			}
			if r.URL.Path == "/api/server/ping" && status < 500 && panicValue == nil {
				return
			}
			state.mutex.Lock()
			route, err, bodyErr := state.route, state.err, state.bodyErr
			state.mutex.Unlock()
			elapsed := time.Since(start)
			level := slog.LevelInfo
			if !strings.HasPrefix(r.URL.Path, "/api/") {
				level = slog.LevelDebug
				route = "web"
			}
			stream := status == 101 || strings.HasPrefix(r.URL.Path, "/api/socket.io") || strings.HasPrefix(r.URL.Path, "/api/futo-backups/socket.io") || strings.Contains(wrapped.Header().Get("Content-Type"), "stream") || strings.Contains(wrapped.Header().Get("Content-Type"), "ndjson") || r.URL.Path == "/api/sync/stream"
			if elapsed >= time.Second && !stream {
				level = slog.LevelWarn
			}
			if status >= 500 {
				level = slog.LevelError
			}
			message, outcome := "HTTP request completed", ""
			// 同时确认请求已取消和错误属于取消链；真实SQL故障、服务内部取消及panic仍按故障记录。
			if panicValue == nil && errors.Is(r.Context().Err(), context.Canceled) && (errors.Is(err, context.Canceled) || errors.Is(err, io.ErrUnexpectedEOF)) {
				level, message, outcome = slog.LevelInfo, "HTTP request canceled", "request_canceled"
			} else if panicValue == nil && errors.Is(err, io.ErrUnexpectedEOF) && errors.Is(bodyErr, io.ErrUnexpectedEOF) {
				level, message, outcome = slog.LevelWarn, "HTTP request body interrupted", "incomplete_request_body"
			}
			if metrics != nil && strings.HasPrefix(r.URL.Path, "/api/") {
				metrics.observe(r.Method, route, status, elapsed, stream, outcome)
			}
			attrs := []slog.Attr{slog.String("method", r.Method), slog.String("route", route), slog.Int("status", status), slog.Int64("duration_ms", elapsed.Milliseconds()), slog.Int("bytes", wrapped.BytesWritten())}
			if outcome != "" {
				attrs = append(attrs, slog.String("outcome", outcome))
			}
			if status >= 500 {
				attrs = append(attrs, ErrorAttrs(err)...)
			}
			slog.LogAttrs(ctx, level, message, attrs...)
			if panicValue != nil {
				panic(panicValue)
			}
		}()
		next.ServeHTTP(wrapped, r)
	})
}
