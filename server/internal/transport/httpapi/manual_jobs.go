package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
)

// manualJobRoutes 在 r 注册手动任务和真实队列作业查询；其余队列控制尚未完成时不挂占位控制器。
func (s *Server) manualJobRoutes(r chi.Router) {
	s.route(r, "GET", "/api/fork/active-files", "queueJob.read", true, s.activeFiles)
	s.route(r, "GET", "/api/fork/thumbnail-issues", "queueJob.read", true, s.thumbnailIssues)
	s.route(r, "POST", "/api/fork/thumbnail-issues/retry", "job.create", true, s.retryThumbnails)
	s.route(r, "GET", "/api/jobs", "job.read", true, s.queueStatusLegacy)
	s.route(r, "GET", "/api/queues", "queue.read", true, s.queueStatusList)
	s.route(r, "GET", "/api/queues/{name}", "queue.read", true, s.queueStatusGet)
	s.route(r, "PUT", "/api/queues/{name}", "queue.update", true, s.queueStatusUpdate)
	s.route(r, "POST", "/api/jobs", "job.create", true, s.manualJobCreate)
	s.route(r, "PUT", "/api/jobs/{name}", "job.create", true, s.queueLegacyCommand)
	s.route(r, "GET", "/api/queues/{name}/jobs", "queueJob.read", true, s.queueJobSearch)
	s.route(r, "DELETE", "/api/queues/{name}/jobs", "queueJob.delete", true, s.queueJobDelete)
}

// manualJobCreate 为已认证管理员 actor 校验 r 的枚举 DTO；向 w 返回原无正文 204，仅代表任务入队。
func (s *Server) manualJobCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Name string `json:"name"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if _, ok := application.ManualJobSpec(body.Name); !ok {
		return invalidBody()
	}
	if e := s.manualJobs.Create(r.Context(), body.Name); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) activeFiles(w http.ResponseWriter, r *http.Request, _ domain.Actor) error {
	rows, err := s.manualJobs.ActiveFiles(r.Context(), r.URL.Query().Get("node"))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rows)
	return nil
}
