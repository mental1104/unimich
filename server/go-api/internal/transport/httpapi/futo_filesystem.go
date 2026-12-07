package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"net/url"
	"strings"
)

// futoFilesystemRoutes 注册原管理员/all 文件浏览入口，不授予普通媒体账号主机目录访问权。
func (s *Server) futoFilesystemRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/fs", "all", true, s.futoFileListing)
}

// futoQueryText 保留原 querystring 对分号、+ 和非法百分号的宽容解码；不把坏字段静默丢弃为默认根目录。
func futoQueryText(raw string) string {
	const hex = "0123456789abcdefABCDEF"
	var clean strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '%' && (i+2 >= len(raw) || !strings.ContainsRune(hex, rune(raw[i+1])) || !strings.ContainsRune(hex, rune(raw[i+2]))) {
			clean.WriteString("%25")
		} else {
			clean.WriteByte(raw[i])
		}
	}
	value, _ := url.QueryUnescape(clean.String())
	return string([]rune(value))
}

// futoListingPath 从 r 解析原可选字符串 path；重复键按数组报 Zod type 错误，缺失才返回 /。
func futoListingPath(r *http.Request) (string, error) {
	path := "/"
	values := []string{}
	for i, part := range strings.Split(r.URL.RawQuery, "&") {
		if i >= 1000 {
			break
		}
		key, value, _ := strings.Cut(part, "=")
		if futoQueryText(key) == "path" {
			values = append(values, futoQueryText(value))
		}
	}
	if len(values) > 1 {
		return "", hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", json.RawMessage(`[]`), []any{"path"})})
	}
	if len(values) == 1 {
		path = values[0]
	}
	return path, nil
}

// futoFileListing 在已鉴权 r 下枚举实际目录，路径查询与快照浏览共用原校验，w 只输出真实结果。
func (s *Server) futoFileListing(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	path, e := futoListingPath(r)
	if e != nil {
		return e
	}
	value, e := s.futoFilesystem.List(r.Context(), path)
	if e != nil {
		return futoIntegrationError(e, "Failed to get file listing")
	}
	writeJSON(w, 200, value)
	return nil
}
