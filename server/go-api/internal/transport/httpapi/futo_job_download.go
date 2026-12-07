package httpapi

import (
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
	"time"
)

// futoJobLogDownload 下载实际普通任务日志，保持原管理员门禁和 UUID DTO。
func (s *Server) futoJobLogDownload(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.futoDownloadLog(w, r, false)
}

// futoJobSupportDownload 下载实际支持日志；本地日志保持原内容，不套用云上传脱敏。
func (s *Server) futoJobSupportDownload(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.futoDownloadLog(w, r, true)
}

// futoDownloadLog 校验 id 并发送原日志附件；SQL 失败使用原拦截器消息，发送阶段错误保留原通用 500。
func (s *Server) futoDownloadLog(w http.ResponseWriter, r *http.Request, support bool) error {
	id, e := futoScheduleID(r)
	if e != nil {
		return e
	}
	file, directory, e := s.futoJobs.DownloadLog(r.Context(), id, support)
	if e != nil {
		var fault *domain.Fault
		if errors.As(e, &fault) {
			return e
		}
		message := "Failed to download job log"
		if support {
			message = "Failed to download job support log"
		}
		return futoIntegrationError(e, message)
	}
	if directory {
		s.notFound(w, r)
		return nil
	}
	defer file.Stream.Close()
	etag := fmt.Sprintf("W/\"%x-%x\"", file.Stat.Size, file.Stat.ModifiedAt.UnixMilli())
	modified := file.Stat.ModifiedAt.UTC().Truncate(time.Second)
	// 此控制器使用原 Express download 默认 public/max-age=0，而非媒体控制器的私有缓存和 inline 头。
	w.Header().Set("Content-Type", "application/jsonl")
	w.Header().Set("Content-Disposition", "attachment; filename="+file.Name)
	w.Header().Set("Cache-Control", "public, max-age=0")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
	if match := r.Header.Get("If-Match"); match != "" && match != "*" && !expressFileETagMatch(match, etag) {
		return futoLogTransferError(w, etag, modified)
	}
	if date, e := http.ParseTime(r.Header.Get("If-Unmodified-Since")); r.Header.Get("If-Match") == "" && e == nil && modified.After(date) {
		return futoLogTransferError(w, etag, modified)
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
	// Go ServeContent 对零字节文件忽略 Range；原 send 对合法但不可满足的范围仍走 416→通用 500。
	if file.Stat.Size == 0 && request.Header.Get("Range") != "" {
		w.Header().Set("Content-Range", "bytes */0")
		return futoLogTransferError(w, etag, modified)
	}
	response := &mediaResponseWriter{ResponseWriter: w}
	http.ServeContent(response, request, file.Name, modified, file.Stream)
	if response.status >= 400 {
		return futoLogTransferError(w, etag, modified)
	}
	return nil
}

// expressFileETagMatch 按原 send/fresh 比较逗号分隔的弱/强 ETag；不把任意字符串子串当作有效标签。
func expressFileETagMatch(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.Trim(candidate, " ")
		if candidate == etag || candidate == "W/"+etag || "W/"+candidate == etag {
			return true
		}
	}
	return false
}

// expressFileFresh 按冻结 fresh 的请求 no-cache 与 If-None-Match 优先规则判定，保持原弱标签比较。
func expressFileFresh(r *http.Request, etag string, modified time.Time) bool {
	for _, directive := range strings.Split(r.Header.Get("Cache-Control"), ",") {
		if strings.TrimSpace(directive) == "no-cache" {
			return false
		}
	}
	none, since := r.Header.Get("If-None-Match"), r.Header.Get("If-Modified-Since")
	if none == "" && since == "" {
		return false
	}
	if none != "" {
		return none == "*" || expressFileETagMatch(none, etag)
	}
	if since != "" {
		date, e := http.ParseTime(since)
		if e != nil || modified.After(date) {
			return false
		}
	}
	return true
}

// futoLogTransferError 恢复原 send 的附件/范围/缓存头，交给 JSON 错误层发送原通用 500；不暴露文件内容和底层路径。
func futoLogTransferError(w http.ResponseWriter, etag string, modified time.Time) error {
	w.Header().Del("Content-Length")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=0")
	w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
	return &domain.Fault{Kind: domain.Internal, Message: "Internal server error"}
}
