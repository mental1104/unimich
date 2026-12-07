package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// panoramaRoutes 注册原七个私有入口和Express自动HEAD行为；所有入口保留asset.view门禁。
func (s *Server) panoramaRoutes(r chi.Router) {
	r = r.With(panoramaResponses)
	for _, method := range []string{"GET", "HEAD"} {
		s.route(r, method, "/api/fork/insta360-preview/{id}", "asset.view", false, s.panoramaStatus)
		s.route(r, method, "/api/fork/insta360-preview/{id}/video.mp4", "asset.view", false, s.panoramaPlayback)
		s.route(r, method, "/api/fork/insta360-preview/{id}/stream", "asset.view", false, s.panoramaStreamStatus)
		s.route(r, method, "/api/fork/insta360-preview/{id}/stream/{filename}", "asset.view", false, s.panoramaStreamFile)
	}
	s.route(r, "POST", "/api/fork/insta360-preview/{id}", "asset.view", false, s.panoramaPrepare)
	s.route(r, "POST", "/api/fork/insta360-preview/{id}/stream", "asset.view", false, s.panoramaPrepareStream)
	s.route(r, "POST", "/api/fork/insta360-preview/{id}/stream/diagnostic", "asset.view", false, s.panoramaDiagnostic)
}

// panoramaStatus 经原v4参数校验后读取状态，不因轮询生成缓存。
func (s *Server) panoramaStatus(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原Header拦截器先于参数管道执行，非法UUID也保留私有缓存策略。
	w.Header().Set("Cache-Control", "private, no-store")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	state, e := s.panorama.Status(r.Context(), actor, chi.URLParam(r, "id"))
	if e != nil {
		return panoramaError(e, "Failed to status")
	}
	writeJSON(w, 200, struct {
		State domain.PanoramaState `json:"state"`
	}{state})
	return nil
}

// panoramaPrepare 只处理显式生成请求，复用原固定状态和繁忙错误，不接受任意媒体路径。
func (s *Server) panoramaPrepare(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原Header拦截器先于参数管道执行，非法UUID也保留私有缓存策略。
	w.Header().Set("Cache-Control", "private, no-store")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	state, e := s.panorama.Prepare(r.Context(), actor, chi.URLParam(r, "id"))
	if e != nil {
		return panoramaError(e, "Failed to prepare")
	}
	writeJSON(w, 200, struct {
		State domain.PanoramaState `json:"state"`
	}{state})
	return nil
}

// panoramaStreamStatus 保留部分可播/完整和缺省时长字段，HEAD同样执行权限与状态检查。
func (s *Server) panoramaStreamStatus(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原Header拦截器先于参数管道执行，非法UUID也保留私有缓存策略。
	w.Header().Set("Cache-Control", "private, no-store")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	state, e := s.panorama.StreamStatus(r.Context(), actor, chi.URLParam(r, "id"))
	if e != nil {
		return panoramaError(e, "Failed to stream status")
	}
	writeJSON(w, 200, state)
	return nil
}

// panoramaPosition 复现原Body('positionSeconds')：未提供为0，显式null/字符串/非有限/负数均拒绝。
func panoramaPosition(r *http.Request) (float64, error) {
	if r.Body == nil {
		return 0, nil
	}
	raw, e := io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
	if e != nil {
		return 0, e
	}
	if len(raw) == 0 {
		return 0, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return 0, nil
	}
	value, exists := fields["positionSeconds"]
	if !exists {
		return 0, nil
	}
	invalid := &domain.Fault{Kind: domain.Invalid, Message: "Invalid playback position"}
	if string(value) == "null" {
		return 0, invalid
	}
	var n float64
	if json.Unmarshal(value, &n) != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0, invalid
	}
	return n, nil
}

// panoramaPrepareStream 按原方法校验位置后申请窗口，读取结果不等同于整片完成。
func (s *Server) panoramaPrepareStream(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原Header拦截器先于参数管道执行，非法UUID也保留私有缓存策略。
	w.Header().Set("Cache-Control", "private, no-store")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	position, e := panoramaPosition(r)
	if e != nil {
		return e
	}
	state, e := s.panorama.PrepareStream(r.Context(), actor, chi.URLParam(r, "id"), position)
	if e != nil {
		return panoramaError(e, "Failed to prepare stream")
	}
	writeJSON(w, 200, state)
	return nil
}

// panoramaPlayback 复用原sendFile的404边界与Range/条件请求，不添加原响应不存在的下载文件名。
func (s *Server) panoramaPlayback(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	file, e := s.panorama.Playback(r.Context(), actor, chi.URLParam(r, "id"))
	if e != nil {
		return &domain.Fault{Kind: domain.Missing, Message: "Not Found"}
	}
	return serveExpressFile(w, r, file, "private, max-age=86400, no-transform, stale-while-revalidate=2592000, stale-if-error=2592000")
}

// panoramaSharedQuery 只编码原key/slug单值，重复参数按原Express数组忽略；URLSearchParams保留星号并转义波浪线。
func panoramaSharedQuery(r *http.Request) string {
	pairs := []string{}
	for _, key := range []string{"key", "slug"} {
		values := r.URL.Query()[key]
		if len(values) == 1 {
			escaped := url.QueryEscape(values[0])
			escaped = strings.ReplaceAll(strings.ReplaceAll(escaped, "~", "%7E"), "%2A", "*")
			pairs = append(pairs, key+"="+escaped)
		}
	}
	return strings.Join(pairs, "&")
}

var panoramaAnyUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// panoramaStreamFile 原单独ParseUUIDPipe接受通用UUID，保留文件/清单两条响应链，不启动生成。
func (s *Server) panoramaStreamFile(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !panoramaAnyUUID.MatchString(id) {
		return &domain.Fault{Kind: domain.Invalid, Message: "Validation failed (uuid is expected)"}
	}
	value, e := s.panorama.StreamFile(r.Context(), actor, id, chi.URLParam(r, "filename"), panoramaSharedQuery(r))
	if e != nil {
		return panoramaError(e, "Failed to stream file")
	}
	if value.Playlist == nil {
		return serveExpressFile(w, r, value.Media, "private, max-age=86400, no-transform, stale-while-revalidate=2592000, stale-if-error=2592000")
	}
	sendPanoramaPlaylist(w, r, *value.Playlist)
	return nil
}

// panoramaDiagnostic 保留资源权限先于载荷校验和204空响应，不保存任意日志或原始User-Agent。
func (s *Server) panoramaDiagnostic(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原Header拦截器先于参数管道执行，非法UUID也保留私有缓存策略。
	w.Header().Set("Cache-Control", "private, no-store")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	var raw []byte
	var e error
	if r.Body != nil {
		raw, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if e != nil {
			return e
		}
	}
	if e = s.panorama.Report(r.Context(), actor, chi.URLParam(r, "id"), raw, r.UserAgent()); e != nil {
		return panoramaError(e, "Failed to playback diagnostic")
	}
	writeJSON(w, 204, nil)
	return nil
}

// panoramaError 保留本用例已建模的HTTP异常，包括原显式generation failed；不向客户端返回底层SDK/文件路径。
func panoramaError(e error, message string) error {
	var failure *domain.Fault
	if errors.As(e, &failure) {
		return e
	}
	return &domain.Fault{Kind: domain.Internal, Message: message}
}
