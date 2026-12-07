package httpapi

import (
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// redirectMedia 按原 text/plain、text/html 提供顺序和 Accept 质量/匹配度选择格式；两者均拒绝时保留空正文。
func redirectMedia(accept string) string {
	if strings.TrimSpace(accept) == "" {
		return "text/plain"
	}
	bestKind := ""
	bestQ := float64(-1)
	bestSpecificity, bestPosition := -1, int(^uint(0)>>1)
	for _, kind := range []string{"text/plain", "text/html"} {
		quality := float64(0)
		specificity, position := -1, int(^uint(0)>>1)
		for i, item := range strings.Split(accept, ",") {
			media, params, e := mime.ParseMediaType(strings.TrimSpace(item))
			if e != nil {
				continue
			}
			score := -1
			switch media {
			case kind:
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
			if raw, exists := params["q"]; exists {
				q, e = strconv.ParseFloat(raw, 64)
				if e != nil || q < 0 || q > 1 {
					continue
				}
			}
			if score > specificity || score == specificity && (q > quality || q == quality && i < position) {
				quality, specificity, position = q, score, i
			}
		}
		if quality > 0 && (quality > bestQ || quality == bestQ && (specificity > bestSpecificity || specificity == bestSpecificity && position < bestPosition)) {
			bestKind, bestQ, bestSpecificity, bestPosition = kind, quality, specificity, position
		}
	}
	return bestKind
}

// writeMobileRedirect 为受原安装协议控制的 address 返回原 Express 307 的格式/正文；不会构造新的产品协议。
func writeMobileRedirect(w http.ResponseWriter, r *http.Request, address string) {
	w.Header().Set("Location", address)
	w.Header().Add("Vary", "Accept")
	kind := redirectMedia(r.Header.Get("Accept"))
	body := ""
	switch kind {
	case "text/plain":
		body = "Temporary Redirect. Redirecting to " + address
	case "text/html":
		escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#39;").Replace(address)
		body = "<!DOCTYPE html><head><title>Temporary Redirect</title></head><body><p>Temporary Redirect. Redirecting to " + escaped + "</p></body>"
	}
	if kind != "" {
		w.Header().Set("Content-Type", kind+"; charset=utf-8")
		// 原compression对可压缩类型先发布协商头，即使307正文小于压缩阈值。
		w.Header().Set("Vary", "Accept, Accept-Encoding")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(307)
	if r.Method != "HEAD" {
		_, _ = w.Write([]byte(body))
	}
}
