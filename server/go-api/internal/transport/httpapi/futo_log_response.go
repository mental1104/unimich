package httpapi

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// fileJSONResponseWriter 只暂存文件路由的小型 JSON 错误；实际图片/JSONL 流直接写出，不把大文件缓冲到内存。
type fileJSONResponseWriter struct {
	http.ResponseWriter
	status       int
	jsonResponse bool
	body         bytes.Buffer
}

// WriteHeader 根据最终 MIME 选择 JSON 错误封套或直接文件传输，状态只发布一次。
func (w *fileJSONResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	mime, _, _ := strings.Cut(w.Header().Get("Content-Type"), ";")
	w.jsonResponse = mime == "application/json"
	if !w.jsonResponse {
		w.ResponseWriter.WriteHeader(status)
	}
}

// Write 仅暂存明确 JSON 封套，其他字节原样流式传输；返回实际写入结果，不隐藏传输错误。
func (w *fileJSONResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if w.jsonResponse {
		return w.body.Write(data)
	}
	return w.ResponseWriter.Write(data)
}

// Unwrap 让标准 ResponseController 仍可访问底层连接能力；此类型不接管连接生命周期。
func (w *fileJSONResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// expressFileJSONResponse 对头像/日志路由的鉴权、DTO 和文件错误使用原 Express 紧凑 JSON、强 ETag 和 Vary。
// handler 的图片/JSONL 成功响应不处理；原文件弱 ETag 在发送层失败后也保留。HEAD 只发布同一正文长度而不写正文。
func expressFileJSONResponse(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 全局边界负责同一JSON的HEAD长度和编码，内层不能先省略正文再让外层重新计算空长度。
		if _, normalized := w.(*fileJSONResponseWriter); normalized {
			next.ServeHTTP(w, r)
			return
		}
		response := &fileJSONResponseWriter{ResponseWriter: w}
		next.ServeHTTP(response, r)
		if !response.jsonResponse {
			return
		}
		var compact bytes.Buffer
		body := response.body.Bytes()
		if json.Compact(&compact, body) == nil {
			body = compact.Bytes()
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if w.Header().Get("ETag") == "" {
			sum := sha1.Sum(body)
			w.Header().Set("ETag", fmt.Sprintf("\"%x-%s\"", len(body), base64.RawStdEncoding.EncodeToString(sum[:])))
		}
		found := false
		for _, entry := range strings.Split(w.Header().Get("Vary"), ",") {
			if strings.EqualFold(strings.TrimSpace(entry), "Accept-Encoding") {
				found = true
			}
		}
		if !found {
			if existing := w.Header().Get("Vary"); existing != "" {
				w.Header().Set("Vary", existing+", Accept-Encoding")
			} else {
				w.Header().Set("Vary", "Accept-Encoding")
			}
		}
		w.WriteHeader(response.status)
		if r.Method != "HEAD" {
			_, _ = w.Write(body)
		}
	})
}
