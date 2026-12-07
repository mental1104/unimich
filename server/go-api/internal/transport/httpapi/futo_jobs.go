package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"strings"
)

// futoJobRoutes 注册原手工备份、任务读取及原始日志下载，均保持管理员/all。
func (s *Server) futoJobRoutes(r chi.Router) {
	s.route(r, "POST", "/api/futo-backups/repository/{id}", "all", true, s.futoBackupCreate)
	s.route(r, "GET", "/api/futo-backups/jobs", "all", true, s.futoJobList)
	s.route(r, "GET", "/api/futo-backups/jobs/{id}", "all", true, s.futoJobGet)
	s.route(r, "DELETE", "/api/futo-backups/jobs/{id}", "all", true, s.futoJobCancel)
	logs := r.With(expressFileJSONResponse)
	s.route(logs, "GET", "/api/futo-backups/jobs/{id}/download", "all", true, s.futoJobLogDownload)
	s.route(logs, "HEAD", "/api/futo-backups/jobs/{id}/download", "all", true, s.futoJobLogDownload)
	s.route(logs, "GET", "/api/futo-backups/jobs/{id}/support-log/download", "all", true, s.futoJobSupportDownload)
	s.route(logs, "HEAD", "/api/futo-backups/jobs/{id}/support-log/download", "all", true, s.futoJobSupportDownload)
	s.route(r, "GET", "/api/futo-backups/repository/{id}/snapshots", "all", true, s.futoSnapshotList)
	s.route(r, "POST", "/api/futo-backups/repository/{id}/snapshots/prune", "all", true, s.futoSnapshotPrune)
	s.route(r, "DELETE", "/api/futo-backups/repository/{id}/snapshots/{snapshot}", "all", true, s.futoSnapshotForget)
	s.route(r, "GET", "/api/futo-backups/repository/{id}/snapshots/{snapshot}/listing", "all", true, s.futoSnapshotListing)
	s.route(r, "POST", "/api/futo-backups/repository/{id}/snapshots/{snapshot}", "all", true, s.futoSnapshotRestore)
	s.route(r, "POST", "/api/futo-backups/repository/{id}/snapshots/{snapshot}/restore-from-point", "all", true, s.futoRestoreFromPoint)
	s.route(r, "GET", "/api/futo-backups/repository/inspect", "all", true, s.futoInspectRepository)
	s.route(r, "GET", "/api/futo-backups/repository/{id}/import", "all", true, s.futoImportCheck)
	s.route(r, "POST", "/api/futo-backups/repository/{id}/import", "all", true, s.futoImportRepository)
}

// futoBackupCreate 沿用原 Param('id') 字符串，不额外加 UUID DTO；只把实际新任务 ID 返回客户端。
func (s *Server) futoBackupCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	job, e := s.futoJobs.Backup(r.Context(), id)
	if e != nil {
		return futoIntegrationError(e, "Failed to create backup")
	}
	writeJSON(w, 201, map[string]string{"jobId": job})
	return nil
}

// futoJobList 校验原必需字符串 repositoryId，允许空值和非 UUID，重复键按原数组类型拒绝。
func (s *Server) futoJobList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	values := []string{}
	for i, part := range strings.Split(r.URL.RawQuery, "&") {
		if i >= 1000 {
			break
		}
		key, value, _ := strings.Cut(part, "=")
		if futoQueryText(key) == "repositoryId" {
			values = append(values, futoQueryText(value))
		}
	}
	if len(values) == 0 {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", nil, []any{"repositoryId"})})
	}
	if len(values) > 1 {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", json.RawMessage(`[]`), []any{"repositoryId"})})
	}
	jobs, e := s.futoJobs.List(r.Context(), values[0])
	if e != nil {
		return futoIntegrationError(e, "Failed to get jobs")
	}
	writeJSON(w, 200, map[string]any{"jobs": jobs})
	return nil
}

// futoJobGet 校验原通用 UUID，读取实际记录和本代进度，未知任务保留 404。
func (s *Server) futoJobGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoScheduleID(r)
	if e != nil {
		return e
	}
	job, e := s.futoJobs.Get(r.Context(), id)
	if e != nil {
		return futoIntegrationError(e, "Failed to get job")
	}
	writeJSON(w, 200, job)
	return nil
}

// futoJobCancel 只受理真实任务取消，保留原 204 空正文，不以此宣称子进程已退出。
func (s *Server) futoJobCancel(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoScheduleID(r)
	if e != nil {
		return e
	}
	if e = s.futoJobs.Cancel(r.Context(), id); e != nil {
		return futoIntegrationError(e, "Failed to cancel job")
	}
	w.WriteHeader(204)
	return nil
}
