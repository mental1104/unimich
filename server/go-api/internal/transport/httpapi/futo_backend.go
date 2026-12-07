package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoBackendRoutes 保留原管理员与默认 all scope，不将可写后端暴露给普通账号或分享身份。
func (s *Server) futoBackendRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/backend", "all", true, s.futoGetBackends)
	s.route(r, "POST", "/api/futo-backups/backend/local", "all", true, s.futoCreateLocalBackend)
}

// futoGetBackends 返回原 backends 外壳和真实在线探测，actor 已完成管理员授权。
func (s *Server) futoGetBackends(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	values, e := s.futoBackends.List(r.Context())
	if e != nil {
		return &domain.Fault{Kind: domain.Internal, Message: "Failed to get backends"}
	}
	writeJSON(w, 200, map[string]any{"backends": values})
	return nil
}

// futoCreateLocalBackend 校验必需字符串 path，保留空值/相对路径，不自行访问或重写用户路径。
func (s *Server) futoCreateLocalBackend(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["path"]
	if queueJSONType(raw) != "string" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", raw, []any{"path"})})
	}
	var path string
	_ = json.Unmarshal(raw, &path)
	value, e := s.futoBackends.CreateLocal(r.Context(), path)
	if e != nil {
		return &domain.Fault{Kind: domain.Internal, Message: "Failed to create local backend"}
	}
	writeJSON(w, 201, map[string]any{"backend": value})
	return nil
}
