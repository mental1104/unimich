package httpapi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// webMIMESource 是原mrmime的公开扩展表，由工具生成，运行时不加载Node。
//
//go:embed testdata/web-mime.json
var webMIMESource []byte

// webHandler 保留原sirv→HTML回退→API顺序，files只读且归API生命周期，model仅查询公开分享元信息。
type webHandler struct {
	files       ports.WebFiles
	model       *application.Web
	maintenance bool
	next        http.Handler
	mimes       map[string]string
}

// NewWeb 为next承接公开前端；maintenance控制原维护回退，environment仅在development启用原默认CORS。
// 普通/维护共用相同静态文件，不运行JS服务端业务；正文解析先于CORS、静态和路由，配置无效时返回错误。
func NewWeb(files ports.WebFiles, model *application.Web, maintenance bool, environment string, next http.Handler) (http.Handler, error) {
	handler := &webHandler{files: files, model: model, maintenance: maintenance, next: next}
	if e := json.Unmarshal(webMIMESource, &handler.mimes); e != nil {
		return nil, e
	}
	return jsonBodyGuard(developmentCORS(environment, handler)), nil
}

// webDecodeURI 保留JS decodeURI不解码的保留ASCII转义；语法或UTF-8非法时沿原sirv保留原始路径。
func webDecodeURI(raw string) string {
	decoded, e := url.PathUnescape(raw)
	if e != nil || !utf8.ValidString(decoded) {
		return raw
	}
	var output strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '%' && i+2 < len(raw) {
			pair, _ := strconv.ParseUint(raw[i+1:i+3], 16, 8)
			if strings.ContainsRune(";/?:@&=+$,#", rune(pair)) {
				output.WriteString(raw[i : i+3])
			} else {
				output.WriteByte(byte(pair))
			}
			i += 2
		} else {
			output.WriteByte(raw[i])
		}
	}
	return output.String()
}

// webAcceptHTML 按唯一可提供的text/html及媒体范围优先级判断Accept；显式q=0不因通配重新启用。
func webAcceptHTML(header string) bool {
	if header == "" {
		return true
	}
	best := -1
	quality := float64(0)
	for _, item := range strings.Split(header, ",") {
		kind, parameters, e := mime.ParseMediaType(strings.TrimSpace(item))
		if e != nil {
			continue
		}
		score := -1
		switch kind {
		case "text/html":
			score = 2
		case "text/*":
			score = 1
		case "*/*":
			score = 0
		}
		if score < 0 {
			continue
		}
		q := float64(1)
		if text, ok := parameters["q"]; ok {
			q, e = strconv.ParseFloat(text, 64)
			if e != nil || math.IsNaN(q) {
				q = 0
			}
		}
		if score > best || score == best && q > quality {
			best, quality = score, q
		}
	}
	return quality > 0
}

// webEscape 对齐原lodash.escape五个HTML字符；不能让分享标题、描述或URL插入HTML属性。
func webEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#39;").Replace(value)
}

// webRender 只替换首个原metadata占位注释，保留整份前端模板和默认标题；没有占位符时原样返回。
func webRender(index []byte, meta domain.WebMetadata) []byte {
	title, description, image := webEscape(meta.Title), webEscape(meta.Description), webEscape(meta.ImageURL)
	imageTag := ""
	if image != "" {
		imageTag = `<meta property="og:image" content="` + image + `" />`
	}
	tags := "\n    <meta name=\"description\" content=\"" + description + "\" />\n\n    <!-- Facebook Meta Tags -->\n    <meta property=\"og:type\" content=\"website\" />\n    <meta property=\"og:title\" content=\"" + title + "\" />\n    <meta property=\"og:description\" content=\"" + description + "\" />\n    " + imageTag
	return bytes.Replace(index, []byte("<!-- metadata:tags -->"), []byte(tags), 1)
}

// webSend 发布原Express文本封套的强ETag和HEAD/304，HTML回退在compression之前，不额外压缩或增加Vary。
func webSend(w http.ResponseWriter, r *http.Request, status int, content string, body []byte) {
	w.Header().Set("Content-Type", content)
	panoramaTextHeaders(w, body)
	w.Header().Del("Vary")
	if status == 200 && panoramaFresh(r, w.Header().Get("ETag")) {
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Length")
		w.WriteHeader(304)
		return
	}
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, _ = w.Write(body)
	}
}

// webInteger 保留原parseInt的前缀十进制和零/NaN回退，不把静态资源Range替换成媒体API的另一种语义。
func webInteger(text string, fallback int64) int64 {
	text = strings.TrimSpace(text)
	end := 0
	if len(text) > 0 && (text[0] == '+' || text[0] == '-') {
		end++
	}
	start := end
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end == start {
		return fallback
	}
	value, e := strconv.ParseInt(text[:end], 10, 64)
	if e != nil {
		if strings.HasPrefix(text, "-") {
			return math.MinInt64
		}
		return math.MaxInt64
	}
	if value == 0 {
		return fallback
	}
	return value
}

// static 在ctx所属请求内查启动缓存并发送选定文件；返回false表示原sirv的next，不改变API错误入口。
func (s *webHandler) static(w http.ResponseWriter, r *http.Request) bool {
	extensions := []string{}
	encoding := r.Header.Get("Accept-Encoding")
	lower := strings.ToLower(encoding)
	if strings.Contains(lower, "br") || strings.Contains(lower, "brotli") {
		extensions = append(extensions, "br")
	}
	if strings.Contains(encoding, "gzip") {
		extensions = append(extensions, "gz")
	}
	extensions = append(extensions, "")
	file, ok := s.files.WebFind(webDecodeURI(r.URL.EscapedPath()), extensions)
	if !ok {
		return false
	}
	etag := fmt.Sprintf(`W/"%d-%d"`, file.Size, file.ModifiedAt.UnixMilli())
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(304)
		return true
	}
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.HasPrefix(webDecodeURI(r.URL.EscapedPath()), "/_app/immutable") {
		w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
	}
	status, start, end := 200, int64(0), file.Size-1
	if value := r.Header.Get("Range"); value != "" {
		status = 206
		parts := strings.Split(strings.Replace(value, "bytes=", "", 1), "-")
		start = webInteger(parts[0], 0)
		if len(parts) > 1 {
			end = webInteger(parts[1], file.Size-1)
		}
		if end >= file.Size {
			end = file.Size - 1
		}
		if start >= file.Size {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", file.Size))
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(416)
			return true
		}
		if start < 0 || end < start {
			webSend(w, r, 500, "application/json; charset=utf-8", []byte(`{"message":"Internal server error"}`))
			return true
		}
	}
	stream, e := s.files.OpenWeb(r.Context(), file)
	if e != nil {
		webSend(w, r, 500, "application/json; charset=utf-8", []byte(`{"message":"Internal server error"}`))
		return true
	}
	defer stream.Close()
	name := file.Name
	compressed := ""
	if strings.HasSuffix(name, ".br") {
		compressed = "br"
		name = strings.TrimSuffix(name, ".br")
	} else if strings.HasSuffix(name, ".gz") {
		compressed = "gzip"
		name = strings.TrimSuffix(name, ".gz")
	}
	kind := s.mimes[strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")]
	if kind == "text/html" {
		kind += ";charset=utf-8"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.Header().Set("Last-Modified", file.ModifiedAt.UTC().Format(http.TimeFormat))
	w.Header().Set("ETag", etag)
	if compressed != "" {
		w.Header().Set("Content-Encoding", compressed)
	}
	if status == 206 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, file.Size))
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, e = stream.Seek(start, io.SeekStart)
		if e == nil {
			_, _ = io.CopyN(w, stream, end-start+1)
		}
	}
	return true
}

// ServeHTTP 先提供静态文件，再按原raw URL前缀处理正常HTML/分享或维护重定向，最后交原API/Socket.IO。
func (s *webHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.static(w, r) {
		return
	}
	raw := r.URL.RequestURI()
	excluded := strings.HasPrefix(raw, "/api")
	for _, prefix := range []string{"/.well-known/immich", "/.well-known/webauthn", "/custom.css", "/favicon.ico"} {
		excluded = excluded || strings.HasPrefix(raw, prefix)
	}
	if excluded || (r.Method != "GET" && r.Method != "HEAD") || (s.maintenance && r.Method != "GET") {
		s.next.ServeHTTP(w, r)
		return
	}
	if s.maintenance && !strings.HasPrefix(raw, "/maintenance") {
		address := "/maintenance?" + url.Values{"continue": []string{r.URL.EscapedPath()}}.Encode()
		w.Header().Set("Location", address)
		w.Header().Set("Vary", "Accept")
		kind := redirectMedia(r.Header.Get("Accept"))
		body := ""
		if kind == "text/plain" {
			body = "Found. Redirecting to " + address
		} else if kind == "text/html" {
			body = "<!DOCTYPE html><head><title>Found</title></head><body><p>Found. Redirecting to " + webEscape(address) + "</p></body>"
		}
		if kind != "" {
			w.Header().Set("Content-Type", kind+"; charset=utf-8")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(302)
		_, _ = w.Write([]byte(body))
		return
	}
	if !s.maintenance && !webAcceptHTML(r.Header.Get("Accept")) {
		message := fmt.Sprintf("The route %s was requested as %s, but only returns text/html", r.URL.EscapedPath(), r.Header.Get("Accept"))
		body, _ := domain.FutoJSON(struct {
			Message string `json:"message"`
		}{message})
		webSend(w, r, 406, "application/json; charset=utf-8", body)
		return
	}
	status, body := 200, s.files.WebIndex()
	if !s.maintenance {
		for _, prefix := range []string{"/share/", "/s/"} {
			if strings.HasPrefix(raw, prefix) && len(raw) > len(prefix) {
				key, slug := "", ""
				if prefix == "/share/" {
					key = raw[len(prefix):]
				} else {
					slug = raw[len(prefix):]
				}
				origin := ""
				if host := requestHost(r); host != "" {
					origin = requestProtocol(r) + "://" + host
				}
				meta, e := s.model.Metadata(r.Context(), key, slug, origin)
				if e != nil {
					status = 404
				} else if meta != nil {
					body = webRender(body, *meta)
				}
				break
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	webSend(w, r, status, "text/html; charset=utf-8", body)
}
