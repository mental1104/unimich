// Package observability 实现普通文本/可选 JSON 日志和请求关联，不改变业务协议或后台任务负载。
package observability

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var runtimeLevel slog.LevelVar

// Handler 输出时间、等级、PID、文件行号、函数与消息；锁由所有派生 logger 共享，防止并发交错。
type Handler struct {
	out   io.Writer
	mutex *sync.Mutex
	level slog.Leveler
	color bool
	attrs []slog.Attr
	group string
	json  slog.Handler
}

// NewHandler 接受 text/json 与 auto/always/never 颜色模式；JSON 不包含 ANSI，未知格式由 Configure 拒绝。
func NewHandler(out io.Writer, format string, color bool, level slog.Leveler) *Handler {
	h := &Handler{out: out, mutex: &sync.Mutex{}, level: level, color: color}
	if format == "json" {
		h.json = slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level, AddSource: true}).WithAttrs([]slog.Attr{slog.Int("pid", os.Getpid())})
	}
	return h
}

// Enabled 按当前可动态更新的阈值过滤所有 logger；默认 INFO。
func (h *Handler) Enabled(_ context.Context, level slog.Level) bool { return level >= h.level.Level() }

// Handle 写入单行日志；消息换行转义，属性不包含 HTTP 请求正文或认证头。
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	if h.json != nil {
		if id := RequestID(ctx); id != "" {
			r.AddAttrs(slog.String("request_id", id))
		}
		return h.json.Handle(ctx, r)
	}
	frame, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
	name := frame.Function
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	level := r.Level.String()
	if h.color {
		code := "36"
		if r.Level >= slog.LevelError {
			code = "31"
		} else if r.Level >= slog.LevelWarn {
			code = "33"
		} else if r.Level >= slog.LevelInfo {
			code = "32"
		}
		level = "\x1b[" + code + "m" + level + "\x1b[0m"
	}
	line := fmt.Sprintf("%s | %-5s | pid=%d | %s:%d | %s | %s", r.Time.Format("2006-01-02 15:04:05.000 -07:00"), level, os.Getpid(), filepath.Base(frame.File), frame.Line, name, oneLine(r.Message))
	if id := RequestID(ctx); id != "" {
		line += " | request_id=" + id
	}
	for _, a := range h.attrs {
		line += formatAttr(a, "")
	}
	r.Attrs(func(a slog.Attr) bool { line += formatAttr(a, h.group); return true })
	h.mutex.Lock()
	defer h.mutex.Unlock()
	_, err := io.WriteString(h.out, line+"\n")
	return err
}

// oneLine 防止错误中的换行破坏一条日志的边界，不记录或解析请求数据。
func oneLine(s string) string { return strings.NewReplacer("\r", "\\r", "\n", "\\n").Replace(s) }

// formatAttr 把普通属性输出为 key=value，保留 slog 分组语义但不强制普通文本采用 JSON。
func formatAttr(a slog.Attr, prefix string) string {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return ""
	}
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	if a.Value.Kind() == slog.KindGroup {
		var text string
		for _, child := range a.Value.Group() {
			text += formatAttr(child, key)
		}
		return text
	}
	return " | " + key + "=" + oneLine(a.Value.String())
}

// WithAttrs 创建独立属性切片，避免并发 logger 互相修改；共享同一输出锁和级别。
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := *h
	n.attrs = append([]slog.Attr{}, h.attrs...)
	for _, a := range attrs {
		if h.group != "" {
			a = slog.Group(h.group, a)
		}
		n.attrs = append(n.attrs, a)
	}
	if h.json != nil {
		n.json = h.json.WithAttrs(attrs)
	}
	return &n
}

// WithGroup 返回派生 logger，保持父 logger 的字段和线程安全。
func (h *Handler) WithGroup(name string) slog.Handler {
	n := *h
	if name != "" {
		if n.group != "" {
			n.group += "."
		}
		n.group += name
	}
	if h.json != nil {
		n.json = h.json.WithGroup(name)
	}
	return &n
}

// Configure 设置进程输出：UNIMICH_LOG_FORMAT=text/json；颜色 auto/always/never，管道默认不着色。
// level 接受原 IMMICH_LOG_LEVEL 值以及 INFO/DEBUG/WARN/ERROR 别名；不写日志文件。
func Configure(out *os.File, level string) error {
	format := strings.ToLower(os.Getenv("UNIMICH_LOG_FORMAT"))
	if format == "" {
		format = "text"
	}
	if format != "text" && format != "json" {
		return fmt.Errorf("invalid UNIMICH_LOG_FORMAT")
	}
	colorMode := strings.ToLower(os.Getenv("UNIMICH_LOG_COLOR"))
	if colorMode == "" {
		colorMode = "auto"
	}
	if colorMode != "auto" && colorMode != "always" && colorMode != "never" {
		return fmt.Errorf("invalid UNIMICH_LOG_COLOR")
	}
	stat, _ := out.Stat()
	color := colorMode == "always" || colorMode == "auto" && stat != nil && stat.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
	SetLevel(level, true)
	slog.SetDefault(slog.New(NewHandler(out, format, color, &runtimeLevel)))
	return nil
}

// SetLevel 将原 Nest 等级映射为 Go 等级；enabled=false 保留关闭日志配置，空值默认 INFO。
func SetLevel(level string, enabled bool) {
	v := slog.LevelInfo
	switch strings.ToLower(level) {
	case "debug", "verbose":
		v = slog.LevelDebug
	case "warn", "warning":
		v = slog.LevelWarn
	case "error":
		v = slog.LevelError
	case "fatal":
		v = slog.LevelError + 4
	}
	if !enabled {
		v = 127
	}
	runtimeLevel.Set(v)
}

// ApplyConfiguration 响应现有管理配置，环境等级具有原有优先级；不输出任何配置内容。
func ApplyConfiguration(config map[string]any, override string) {
	logging, _ := config["logging"].(map[string]any)
	enabled := true
	if b, ok := logging["enabled"].(bool); ok {
		enabled = b
	}
	level, _ := logging["level"].(string)
	if override != "" {
		level = override
		enabled = true
	}
	SetLevel(level, enabled)
}
