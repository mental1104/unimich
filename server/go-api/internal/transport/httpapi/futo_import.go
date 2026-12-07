package httpapi

import (
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoImportCheck 使用 r 的原远端 id 和 backend 查询读取真实仓库；对 w 返回原 readable 布尔，不泄露工具/密钥。
func (s *Server) futoImportCheck(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	backend, e := futoRepositoryBackendQuery(r)
	if e != nil {
		return futoIntegrationError(e, "Failed to check import repository")
	}
	readable, e := s.futoJobs.CheckImport(r.Context(), id, backend)
	if e != nil {
		return futoIntegrationError(e, "Failed to check import repository")
	}
	writeJSON(w, 200, map[string]bool{"readable": readable})
	return nil
}

// futoImportRepository 从 r 的真实后端/远端仓库导入，w 只在验证和登记完成后返回原 201 repository 外壳。
func (s *Server) futoImportRepository(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	backend, e := futoRepositoryBackendQuery(r)
	if e != nil {
		return futoIntegrationError(e, "Failed to import repository")
	}
	value, e := s.futoJobs.Import(r.Context(), id, backend)
	if e != nil {
		return futoIntegrationError(e, "Failed to import repository")
	}
	writeJSON(w, 201, map[string]any{"repository": value})
	return nil
}

// futoInspectRepository 查询 r 的未登记远端仓库；重复 backend 与原数组比较一样不匹配任何后端，仍返回空列表。
func (s *Server) futoInspectRepository(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	backend, e := futoRepositoryBackendQuery(r)
	if e != nil {
		backend = "\x00"
	}
	values, e := s.futoJobs.Inspect(r.Context(), backend)
	if e != nil {
		return futoIntegrationError(e, "Failed to inspect repositories")
	}
	writeJSON(w, 200, map[string]any{"repositories": values})
	return nil
}
