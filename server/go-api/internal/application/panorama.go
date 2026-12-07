package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"log/slog"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Panorama 编排原私有预览权限和缓存；生成只由显式POST触发，读取入口不补跑媒体任务。
type Panorama struct {
	read    *AssetRead
	store   ports.AssetReadStore
	cache   ports.PanoramaCache
	agents  ports.BrowserAgentParser
	enabled bool
	mu      sync.Mutex
	times   map[string]int64
	order   []string
}

// NewPanorama 借用原资源权限/存储/解析器，enabled来自原环境；仅创建有界诊断节流状态。
func NewPanorama(read *AssetRead, store ports.AssetReadStore, cache ports.PanoramaCache, agents ports.BrowserAgentParser, enabled bool) *Panorama {
	return &Panorama{read: read, store: store, cache: cache, agents: agents, enabled: enabled, times: map[string]int64{}}
}

// requireView 在ctx下重新校验当前actor资源范围；共享链接不能继承owner整库，UUID原大小写集合保持原拒绝。
func (s *Panorama) requireView(ctx context.Context, actor domain.Actor, id string) error {
	ok, e := s.read.allowed(ctx, actor, id)
	if e != nil {
		return e
	}
	if !ok || strings.ToLower(id) != id {
		return fault(domain.Invalid, "Not found or no asset.view access")
	}
	return nil
}

// locate 按原顺序检查权限、开关、视频类型、INSV扩展和源文件指纹，不触发生成。
func (s *Panorama) locate(ctx context.Context, actor domain.Actor, id string, stream bool) (domain.PanoramaReference, error) {
	if e := s.requireView(ctx, actor, id); e != nil {
		return domain.PanoramaReference{}, e
	}
	if !s.enabled {
		return domain.PanoramaReference{}, fault(domain.Unavailable, "Panorama preview disabled")
	}
	asset, e := s.store.AssetFile(ctx, id, "video", false)
	if errors.Is(e, ports.ErrNotFound) || e == nil && asset.Type != "VIDEO" {
		return domain.PanoramaReference{}, fault(domain.Missing, "Video not found")
	}
	if e != nil {
		return domain.PanoramaReference{}, e
	}
	if !strings.EqualFold(filepath.Ext(asset.OriginalPath), ".insv") {
		return domain.PanoramaReference{}, fault(domain.Invalid, "Expected INSV video")
	}
	version := domain.PanoramaPreviewVersion
	if stream {
		version = domain.PanoramaStreamVersion
	}
	return s.cache.Locate(ctx, id, asset.OriginalPath, version)
}

// Status 在ctx下只读取actor/id的完整MP4状态；没有缓存保持idle。
func (s *Panorama) Status(ctx context.Context, actor domain.Actor, id string) (domain.PanoramaState, error) {
	p, e := s.locate(ctx, actor, id, false)
	if e != nil {
		return "", e
	}
	return s.cache.Inspect(ctx, p)
}

// Prepare 在ctx下显式启动或复用MP4，其他视频占用全局锁时保留原可重试503。
func (s *Panorama) Prepare(ctx context.Context, actor domain.Actor, id string) (domain.PanoramaState, error) {
	p, e := s.locate(ctx, actor, id, false)
	if e != nil {
		return "", e
	}
	state, e := s.cache.StartRender(ctx, p, false, 0)
	if state == "busy" && e == nil {
		return "", fault(domain.Unavailable, "Panorama renderer busy; retry shortly")
	}
	return state, e
}

// StreamStatus 在ctx下返回原部分可播/完整标志，读取不申请新窗口。
func (s *Panorama) StreamStatus(ctx context.Context, actor domain.Actor, id string) (domain.PanoramaStreamStatus, error) {
	p, e := s.locate(ctx, actor, id, true)
	if e != nil {
		return domain.PanoramaStreamStatus{}, e
	}
	return s.cache.StreamStatus(ctx, p)
}

// PrepareStream 在ctx下先校验原播放位置再校验资源，按位置申请有界窗口，失败自动重试保持原拒绝。
func (s *Panorama) PrepareStream(ctx context.Context, actor domain.Actor, id string, position float64) (domain.PanoramaStreamStatus, error) {
	if math.IsNaN(position) || math.IsInf(position, 0) || position < 0 {
		return domain.PanoramaStreamStatus{}, fault(domain.Invalid, "Invalid playback position")
	}
	p, e := s.locate(ctx, actor, id, true)
	if e != nil {
		return domain.PanoramaStreamStatus{}, e
	}
	state, e := s.cache.StartRender(ctx, p, true, position)
	if e != nil {
		return domain.PanoramaStreamStatus{}, e
	}
	if state == "busy" {
		return domain.PanoramaStreamStatus{}, fault(domain.Unavailable, "Panorama renderer busy; retry shortly")
	}
	if state == domain.PanoramaFailed {
		return domain.PanoramaStreamStatus{}, fault(domain.Internal, "Panorama generation failed")
	}
	return s.cache.StreamStatus(ctx, p)
}

// Playback 在ctx下打开已授权ready MP4并续期；原文件入口统一404由传输层sendFile边界映射。
func (s *Panorama) Playback(ctx context.Context, actor domain.Actor, id string) (MediaDownload, error) {
	p, e := s.locate(ctx, actor, id, false)
	if e != nil {
		return MediaDownload{}, e
	}
	state, e := s.cache.Inspect(ctx, p)
	if e != nil {
		return MediaDownload{}, e
	}
	if state != domain.PanoramaReady {
		return MediaDownload{}, fault(domain.Missing, "Panorama preview not ready")
	}
	if e = s.cache.Touch(ctx, p); e != nil {
		return MediaDownload{}, e
	}
	stream, stat, e := s.cache.Open(ctx, p, "")
	return MediaDownload{Stream: stream, Stat: stat, ContentType: "video/mp4"}, e
}

// PanoramaStreamFile 是已授权清单文本或TS流，媒体流归调用方关闭；Playlist非nil时不能发送文件头。
type PanoramaStreamFile struct {
	Playlist *string
	Media    MediaDownload
}

// StreamFile 在ctx下重新鉴权，读取已提交代；sharedParams仅由传输层按原key/slug构造。
func (s *Panorama) StreamFile(ctx context.Context, actor domain.Actor, id, name, sharedParams string) (PanoramaStreamFile, error) {
	p, e := s.locate(ctx, actor, id, true)
	if e != nil {
		return PanoramaStreamFile{}, e
	}
	if _, e = s.cache.StreamFile(p, name); e != nil {
		return PanoramaStreamFile{}, fault(domain.Missing, "Stream file not found")
	}
	state, e := s.cache.InspectStream(ctx, p)
	if e != nil {
		return PanoramaStreamFile{}, e
	}
	if state != domain.PanoramaReady {
		return PanoramaStreamFile{}, fault(domain.Missing, "Panorama stream not ready")
	}
	if e = s.cache.TouchStream(ctx, p); e != nil {
		return PanoramaStreamFile{}, e
	}
	if strings.HasSuffix(name, ".m3u8") {
		text, e := s.cache.Playlist(ctx, p, name)
		if e != nil {
			return PanoramaStreamFile{}, e
		}
		if sharedParams != "" {
			text = s.rewritePlaylist(p, text, sharedParams)
		}
		return PanoramaStreamFile{Playlist: &text}, nil
	}
	stream, stat, e := s.cache.Open(ctx, p, name)
	if e != nil {
		return PanoramaStreamFile{}, fault(domain.Missing, "Not Found")
	}
	return PanoramaStreamFile{Media: MediaDownload{Stream: stream, Stat: stat, ContentType: "video/mp2t"}}, nil
}

// rewritePlaylist 保留原多行替换的分隔符，仅为固定清单/分片URI附加共享参数，不改外部URL或注释。
func (s *Panorama) rewritePlaylist(p domain.PanoramaReference, text, query string) string {
	var out strings.Builder
	start := 0
	write := func(line string) {
		out.WriteString(line)
		if _, e := s.cache.StreamFile(p, line); e == nil {
			out.WriteByte('?')
			out.WriteString(query)
		}
	}
	for at, r := range text {
		if r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' {
			write(text[start:at])
			end := at + utf8.RuneLen(r)
			out.WriteString(text[at:end])
			start = end
		}
	}
	write(text[start:])
	return out.String()
}

// panoramaDiagnostic 保存原白名单字段，校验后才用于节流和日志；不保存任意播放器对象或原始请求头。
type panoramaDiagnostic struct {
	Stage   string  `json:"stage"`
	Engine  string  `json:"engine"`
	Code    int     `json:"code"`
	Ready   int     `json:"ready"`
	Network int     `json:"network"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Time    float64 `json:"time"`
	Name    string  `json:"name"`
	Message string  `json:"message"`
	Build   string  `json:"build"`
}

var diagnosticName = regexp.MustCompile(`^[a-zA-Z0-9_. -]*$`)
var diagnosticMessage = regexp.MustCompile(`^[\x20-\x7e]*$`)
var unsafeDiagnostic = regexp.MustCompile(`(?i)://|/api/|bearer|cookie|token|password`)

// parseDiagnostic 在JSON边界解析原严格白名单对象，数字不做字符串/空值强制转换，失败保留原固定400。
func parseDiagnostic(raw json.RawMessage) (panoramaDiagnostic, error) {
	var fields map[string]json.RawMessage
	invalid := fault(domain.Invalid, "Invalid playback diagnostic")
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 11 {
		return panoramaDiagnostic{}, invalid
	}
	for _, name := range []string{"stage", "engine", "code", "ready", "network", "width", "height", "time", "name", "message", "build"} {
		value, ok := fields[name]
		if !ok || string(value) == "null" {
			return panoramaDiagnostic{}, invalid
		}
	}
	for _, field := range []string{"code", "ready", "network", "width", "height"} {
		var n float64
		if json.Unmarshal(fields[field], &n) != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < 0 || n > 32768 {
			return panoramaDiagnostic{}, invalid
		}
		fields[field] = json.RawMessage(strconv.FormatInt(int64(n), 10))
	}
	canonical, e := json.Marshal(fields)
	if e != nil {
		return panoramaDiagnostic{}, invalid
	}
	var value panoramaDiagnostic
	if json.Unmarshal(canonical, &value) != nil {
		return panoramaDiagnostic{}, invalid
	}
	if !oneDiagnostic(value.Stage, []string{"media-error", "hls-error", "dimensions-error", "viewer-error"}) || !oneDiagnostic(value.Engine, []string{"native-hls", "mse", "file", "unknown"}) || value.Code < 0 || value.Code > 4 || value.Ready < 0 || value.Ready > 4 || value.Network < 0 || value.Network > 3 || value.Width < 0 || value.Width > 32768 || value.Height < 0 || value.Height > 32768 || value.Time < 0 || value.Time > 86400 || math.IsNaN(value.Time) || math.IsInf(value.Time, 0) || len(value.Name) > 64 || !diagnosticName.MatchString(value.Name) || len(value.Message) > 160 || !diagnosticMessage.MatchString(value.Message) || value.Build != "safari-recovery-1" {
		return panoramaDiagnostic{}, invalid
	}
	return value, nil
}

// oneDiagnostic 匹配原固定枚举，不允许客户端扩展日志类型或能力。
func oneDiagnostic(value string, allowed []string) bool {
	for _, item := range allowed {
		if item == value {
			return true
		}
	}
	return false
}

// Report 在ctx下先校验actor/id，再校验诊断并限流；只写允许字段，不触发生成、修改资产或泄漏原始UA。
func (s *Panorama) Report(ctx context.Context, actor domain.Actor, id string, raw json.RawMessage, ua string) error {
	if e := s.requireView(ctx, actor, id); e != nil {
		return e
	}
	value, e := parseDiagnostic(raw)
	if e != nil {
		return e
	}
	if unsafeDiagnostic.MatchString(value.Message) {
		return fault(domain.Invalid, "Unsafe playback diagnostic")
	}
	key := id + ":" + value.Stage + ":" + value.Engine + ":" + stringCode(value.Code)
	now := time.Now().UnixMilli()
	s.mu.Lock()
	if now-s.times[key] < 10000 {
		s.mu.Unlock()
		return nil
	}
	if len(s.times) >= 256 {
		delete(s.times, s.order[0])
		s.order = s.order[1:]
	}
	if _, ok := s.times[key]; !ok {
		s.order = append(s.order, key)
	}
	s.times[key] = now
	s.mu.Unlock()
	agent, e := s.agents.Parse(ctx, ua)
	if e != nil {
		return e
	}
	record := struct {
		ID string `json:"id"`
		panoramaDiagnostic
		domain.BrowserAgent
	}{id, value, agent}
	data, e := domain.FutoJSON(record)
	if e != nil {
		return e
	}
	slog.Warn("Insta360 playback diagnostic " + string(data))
	return nil
}

// stringCode 转换已经限定0..4的原诊断整数，不接收任意格式或用户文本。
func stringCode(value int) string { return string(rune('0' + value)) }
