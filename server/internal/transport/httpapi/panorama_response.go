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

// panoramaFresh 复现原Express文本/JSON的新鲜度条件；If-None-Match优先于日期，没有Last-Modified时仅日期不能命中。
func panoramaFresh(r *http.Request, etag string) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	// 原fresh按完整且区分大小写的no-cache指令拒绝，不能把带子串或带参数的其他值误当强制刷新。
	for _, directive := range strings.Split(r.Header.Get("Cache-Control"), ",") {
		if strings.TrimSpace(directive) == "no-cache" {
			return false
		}
	}
	match := r.Header.Get("If-None-Match")
	return match != "" && (match == "*" || expressFileETagMatch(match, etag))
}

// panoramaTextHeaders 为原res.send文本/紧凑JSON生成强ETag、字节长度和压缩协商，不处理媒体文件弱ETag。
func panoramaTextHeaders(w http.ResponseWriter, body []byte) {
	if w.Header().Get("ETag") == "" {
		sum := sha1.Sum(body)
		w.Header().Set("ETag", fmt.Sprintf("\"%x-%s\"", len(body), base64.RawStdEncoding.EncodeToString(sum[:])))
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if w.Header().Get("Vary") == "" && !responseNoTransform(w.Header().Get("Cache-Control")) {
		w.Header().Set("Vary", "Accept-Encoding")
	}
}

// panoramaResponses 只缓冲本模块的小型JSON封套，保持原紧凑正文/HEAD/304；实际媒体流直接发送。
func panoramaResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 全局API边界已经负责JSON输出；文件和播放列表仍由各自发送器流式处理。
		if _, normalized := w.(*fileJSONResponseWriter); normalized {
			next.ServeHTTP(w, r)
			return
		}
		res := &fileJSONResponseWriter{ResponseWriter: w}
		next.ServeHTTP(res, r)
		if !res.jsonResponse {
			return
		}
		body := res.body.Bytes()
		var compact bytes.Buffer
		if json.Compact(&compact, body) == nil {
			body = compact.Bytes()
		}
		panoramaTextHeaders(w, body)
		if res.status == 200 && panoramaFresh(r, w.Header().Get("ETag")) {
			w.Header().Del("Content-Type")
			w.Header().Del("Content-Length")
			// 原压缩协商在304分支不产生Vary头。
			w.Header().Del("Vary")
			w.WriteHeader(304)
			return
		}
		w.WriteHeader(res.status)
		if r.Method != "HEAD" {
			_, _ = w.Write(body)
		}
	})
}

// sendPanoramaPlaylist 保留原res.send的字符串缓存/协商行为；共享参数已经在应用层按固定URI重写。
func sendPanoramaPlaylist(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	panoramaTextHeaders(w, []byte(body))
	// 原mpegurl文本不参与压缩过滤，因此不增加Accept-Encoding协商。
	w.Header().Del("Vary")
	if panoramaFresh(r, w.Header().Get("ETag")) {
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Length")
		w.WriteHeader(304)
		return
	}
	w.WriteHeader(200)
	if r.Method != "HEAD" {
		_, _ = w.Write([]byte(body))
	}
}
