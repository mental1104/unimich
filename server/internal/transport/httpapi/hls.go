package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// hlsRoutes 注册原官方 HLS 与 Fork 复用入口；GET 的 HEAD 别名同样执行鉴权和原业务，不伪造文件。
func (s *Server) hlsRoutes(router chi.Router) {
	for _, method := range []string{"GET", "HEAD"} {
		s.route(router, method, "/api/assets/{id}/video/stream/main.m3u8", "asset.view", false, s.hlsMain)
		s.route(router, method, "/api/assets/{id}/video/stream/{sessionId}/{variantIndex}/playlist.m3u8", "asset.view", false, s.hlsMedia)
		s.route(router, method, "/api/assets/{id}/video/stream/{sessionId}/{variantIndex}/{filename}", "asset.view", false, s.hlsSegment)
		s.route(router, method, "/api/fork/video-playback/capabilities", "asset.view", false, s.hlsCapabilities)
		s.route(router, method, "/api/fork/video-playback/{id}/{sessionId}/main.m3u8", "asset.view", false, s.hlsReusableMain)
	}
	s.route(router, "DELETE", "/api/assets/{id}/video/stream/{sessionId}", "asset.view", false, s.hlsEnd)
	s.route(router, "DELETE", "/api/fork/video-playback/{id}/{sessionId}", "asset.view", false, s.hlsReusableEnd)
}

// hlsNumber 保留已执行的 JS Number 字符串转换（含十六进制、空串），拒绝非有限/负值及非安全整数。
func hlsNumber(raw string, integer bool, path string) (float64, error) {
	text := strings.TrimSpace(raw)
	var number float64
	var e error
	if text == "" {
		number = 0
	} else if strings.HasPrefix(strings.ToLower(text), "0x") || strings.HasPrefix(strings.ToLower(text), "0o") || strings.HasPrefix(strings.ToLower(text), "0b") {
		var n uint64
		n, e = strconv.ParseUint(text, 0, 64)
		number = float64(n)
	} else {
		number, e = strconv.ParseFloat(text, 64)
	}
	if e != nil {
		number = math.NaN()
	}
	if issue := hlsNumericIssue(path, number, integer); issue != nil {
		return 0, issue
	}
	return number, nil
}

// hlsVariant 校验 r 的 UUID/档位，返回已转换数值；授权由外层 route 先执行。
func hlsVariant(r *http.Request) (string, string, int, error) {
	id, session := chi.URLParam(r, "id"), chi.URLParam(r, "sessionId")
	issues := hlsIssues(hlsUUIDs(r, "id", "sessionId"))
	index, e := hlsNumber(chi.URLParam(r, "variantIndex"), true, "variantIndex")
	issues = append(issues, hlsIssues(e)...)
	return id, session, int(index), hlsValidation(issues)
}

// hlsHeader 读取 r 的可选 name 单值数值头，integer 表示段索引；nil 表示原头未提供。
func hlsHeader(r *http.Request, name string, integer bool) (*float64, error) {
	values, exists := r.Header[http.CanonicalHeaderKey(name)]
	if !exists {
		return nil, nil
	}
	number, e := hlsNumber(hlsHeaderValue(values), integer, name)
	return &number, e
}

// writeHLSPlaylist 向 w 发送已完成 body，保留 HEAD 的长度/类型及无正文语义。
func writeHLSPlaylist(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(200)
	if r.Method != "HEAD" {
		_, _ = io.WriteString(w, body)
	}
}

// hlsMain 为 actor 的 r 创建真实租约；只有字面 preview=true 启用原静音预览档位。
func (s *Server) hlsMain(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-cache")
	id := chi.URLParam(r, "id")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	body, e := s.hls.Main(r.Context(), actor, id, r.URL.Query().Get("preview") == "true", "")
	if e != nil {
		return e
	}
	writeHLSPlaylist(w, r, body)
	return nil
}

// hlsReusableMain 复用 actor/id/本次打开 UUID 的确定性租约，不向分享身份开放。
func (s *Server) hlsReusableMain(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	id, playbackID := chi.URLParam(r, "id"), chi.URLParam(r, "sessionId")
	if e := hlsUUIDs(r, "id", "sessionId"); e != nil {
		return e
	}
	var body string
	var e error
	if r.URL.Query().Get("profile") == "mobile-original" {
		body, e = s.hls.OriginalPlaylist(r.Context(), actor, id, playbackID)
	} else if r.URL.Query().Get("profile") == "mobile-hd" {
		body, e = s.hls.MobilePlaylist(r.Context(), actor, id, playbackID)
	} else {
		body, e = s.hls.Main(r.Context(), actor, id, false, playbackID)
	}
	if e != nil {
		return e
	}
	writeHLSPlaylist(w, r, body)
	return nil
}

// hlsMedia 读取 actor 的 r 会话媒体列表及原位置提示，不把任意档位索引当作已生成文件。
func (s *Server) hlsMedia(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-cache")
	id, session, index, e := hlsVariant(r)
	if e != nil {
		return e
	}
	position, e := hlsHeader(r, "x-immich-hls-pos", false)
	if e != nil {
		return e
	}
	body, e := s.hls.Media(r.Context(), actor, id, session, index, position)
	if e != nil {
		return e
	}
	writeHLSPlaylist(w, r, body)
	return nil
}

// hlsSegment 验证 r 文件名/初始化提示，等待原 worker 缓存并通过统一发送层保留 Range/ETag/HEAD。
func (s *Server) hlsSegment(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, session, index, e := hlsVariant(r)
	filename := chi.URLParam(r, "filename")
	issues := hlsIssues(e)
	issues = append(issues, hlsIssues(hlsFilenameIssue(filename))...)
	if e := hlsValidation(issues); e != nil {
		return e
	}
	hint, e := hlsHeader(r, "x-immich-hls-msn", true)
	if e != nil {
		return e
	}
	var initHint *int
	if hint != nil {
		value := int(*hint)
		initHint = &value
	}
	file, e := s.hls.Segment(r.Context(), actor, id, session, index, filename, initHint)
	if e != nil {
		return e
	}
	return serveMediaDownload(w, r, file)
}

// hlsEnd 在 ctx 下请求释放原会话，r/w 的 204 不承诺 worker 已完成异步目录清理。
func (s *Server) hlsEnd(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.endHLS(w, r, actor, false)
}

// hlsReusableEnd 为 r 的本次打开 UUID 请求结束派生租约，权限每次重新校验。
func (s *Server) hlsReusableEnd(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.endHLS(w, r, actor, true)
}

// endHLS 按 reusable 区分会话身份，验证 r 后向 w 返回异步结束请求的原 204。
func (s *Server) endHLS(w http.ResponseWriter, r *http.Request, actor domain.Actor, reusable bool) error {
	id, session := chi.URLParam(r, "id"), chi.URLParam(r, "sessionId")
	if e := hlsUUIDs(r, "id", "sessionId"); e != nil {
		return e
	}
	if e := s.hls.End(r.Context(), actor, id, session, reusable); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// hlsCapabilities 为 actor 返回当前配置开关，r 取消传播，HEAD 保留响应长度但不写正文。
func (s *Server) hlsCapabilities(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "no-store")
	body, e := s.hls.Capabilities(r.Context())
	if e != nil {
		return e
	}
	raw, e := json.Marshal(body)
	if e != nil {
		return e
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(200)
	if r.Method != "HEAD" {
		_, _ = w.Write(raw)
	}
	return nil
}

// hlsSegmentName 固定为原公开文件名白名单，避免每请求编译正则或开放任意缓存文件。
var hlsSegmentName = regexp.MustCompile(`^(init\.mp4|seg_\d+\.m4s)$`)
