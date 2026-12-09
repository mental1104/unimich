package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"net/http"
)

// contentIndexRoutes 仅新增管理员 Fork 接口，沿用原 queue.read/update 权限，不扩展官方队列枚举。
func (s *Server) contentIndexRoutes(r chi.Router) {
	s.route(r, "GET", "/api/admin/fork/content-inventory", "queue.read", true, s.contentIndexProgress)
	s.route(r, "PUT", "/api/admin/fork/content-inventory", "queue.update", true, s.contentIndexCommand)
}

// contentIndexProgress 返回实际覆盖和有向任务依赖状态，禁止代理缓存，不读取照片正文。
func (s *Server) contentIndexProgress(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if s.contentIndex == nil {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content inventory unavailable"}
	}
	out, err := s.contentIndex.Progress(r.Context())
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
	return nil
}

// contentIndexCommand 严格校验小 DTO；拒绝未知字段及尾随 JSON，错误不能产生任务副作用。
func (s *Server) contentIndexCommand(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if s.contentIndex == nil {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content inventory unavailable"}
	}
	var body struct {
		Command string `json:"command"`
		JobID   string `json:"jobId"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil {
		return invalidBody()
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return invalidBody()
	}
	if len(body.JobID) > 128 {
		return invalidBody()
	}
	out, err := s.contentIndex.Command(r.Context(), body.Command, body.JobID)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
	return nil
}
