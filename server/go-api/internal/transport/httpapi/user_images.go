package httpapi

import (
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
	"time"
)

// userImageUUIDIssue 保持原 UUID DTO 的 JSON 属性顺序，确保紧凑错误正文的强 ETag 与原响应一致。
type userImageUUIDIssue struct {
	Origin  string   `json:"origin"`
	Code    string   `json:"code"`
	Format  string   `json:"format"`
	Pattern string   `json:"pattern"`
	Path    []string `json:"path"`
	Message string   `json:"message"`
}

// userProfileImage 返回 r 的 id 当前文件，actor 已具精确头像读取 scope；原 None 不覆盖 Express 默认 public/max-age=0。
func (s *Server) userProfileImage(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if !validID(chi.URLParam(r, "id")) {
		issue := operationUUIDIssue([]any{"id"})
		writeJSON(w, 400, struct {
			Message string               `json:"message"`
			Errors  []userImageUUIDIssue `json:"errors"`
		}{Message: "Validation failed", Errors: []userImageUUIDIssue{{Origin: issue.Origin, Code: issue.Code, Format: issue.Format, Pattern: issue.Pattern, Path: []string{"id"}, Message: issue.Message}}})
		return nil
	}
	file, e := s.userImages.Read(r.Context(), chi.URLParam(r, "id"))
	if e != nil {
		return e
	}
	return serveUserImage(w, r, file)
}

// deleteUserProfileImage 仅清除 actor 的引用并投递原清理任务，成功返回无正文 204。
func (s *Server) deleteUserProfileImage(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.userImages.Delete(r.Context(), actor); e != nil {
		return e
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// serveUserImage 发送已打开的 file，保留原 Express 文件前置条件和 Range，发送错误映射头像原 404。
func serveUserImage(w http.ResponseWriter, r *http.Request, file application.MediaDownload) error {
	return serveExpressFile(w, r, file, "public, max-age=0")
}

// serveExpressFile 发送已授权 file，cache 来自控制器固定策略；条件、Range 和错误映射沿用冻结 Express send。
func serveExpressFile(w http.ResponseWriter, r *http.Request, file application.MediaDownload, cache string) error {
	defer file.Stream.Close()
	etag := fmt.Sprintf("W/\"%x-%x\"", file.Stat.Size, file.Stat.ModifiedAt.UnixMilli())
	modified := file.Stat.ModifiedAt.UTC().Truncate(time.Second)
	// 缓存策略由已鉴权控制器提供；文件名头在需要下载名称的控制器设置。
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
	if match := r.Header.Get("If-Match"); match != "" && match != "*" && !expressFileETagMatch(match, etag) {
		return expressTransferError(w, etag, modified, cache)
	}
	if date, e := http.ParseTime(r.Header.Get("If-Unmodified-Since")); r.Header.Get("If-Match") == "" && e == nil && modified.After(date) {
		return expressTransferError(w, etag, modified, cache)
	}
	if expressFileFresh(r, etag, modified) {
		w.Header().Del("Content-Type")
		w.WriteHeader(304)
		return nil
	}
	request := r.Clone(r.Context())
	for _, name := range []string{"If-Match", "If-Unmodified-Since", "If-None-Match", "If-Modified-Since"} {
		request.Header.Del(name)
	}
	if match := request.Header.Get("If-Range"); match != "" {
		fresh := false
		if strings.Contains(match, "\"") {
			fresh = strings.Contains(match, etag)
		} else if date, e := http.ParseTime(match); e == nil {
			fresh = !modified.After(date)
		}
		if !fresh {
			request.Header.Del("Range")
		}
		request.Header.Del("If-Range")
	}
	if header := request.Header.Get("Range"); header != "" {
		normalized := compatibleMediaRange(header, file.Stat.Size)
		if normalized == "" {
			request.Header.Del("Range")
		} else {
			request.Header.Set("Range", normalized)
		}
	}
	// Go ServeContent 对零字节文件忽略 Range；原 send 对合法但不可满足的范围仍走 416→404。
	if file.Stat.Size == 0 && request.Header.Get("Range") != "" {
		w.Header().Set("Content-Range", "bytes */0")
		return expressTransferError(w, etag, modified, cache)
	}
	response := &mediaResponseWriter{ResponseWriter: w}
	http.ServeContent(response, request, file.Name, modified, file.Stream)
	if response.status >= 400 {
		return expressTransferError(w, etag, modified, cache)
	}
	return nil
}

// expressTransferError 保留文件弱标签和控制器 cache/时间头，移除过期长度，再交给原 404 JSON 封套。
func expressTransferError(w http.ResponseWriter, etag string, modified time.Time, cache string) error {
	w.Header().Del("Content-Length")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
	return &domain.Fault{Kind: domain.Missing, Message: "Not Found"}
}
