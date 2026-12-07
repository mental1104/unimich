package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// futoSnapshotParam 返回路由已解码的Param字符串name，不再解码或增加UUID/快照摘要限制。
func futoSnapshotParam(r *http.Request, name string) (string, error) {
	return chi.URLParam(r, name), nil
}

// futoSnapshotRestore 校验 r 的原 target/include DTO 后创建真实恢复任务，对 w 返回 201 任务 ID。
func (s *Server) futoSnapshotRestore(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	snapshot, e := futoSnapshotParam(r, "snapshot")
	if e != nil {
		return e
	}
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	options := domain.FutoRestoreOptions{}
	issues := []domain.ValidationIssue{}
	if raw, exists := body["target"]; exists {
		if queueJSONType(raw) != "string" {
			issues = append(issues, operationTypeIssue("string", raw, []any{"target"}))
		} else {
			var value string
			_ = json.Unmarshal(raw, &value)
			options.Target = &value
		}
	}
	if raw, exists := body["include"]; exists {
		if queueJSONType(raw) != "array" {
			issues = append(issues, operationTypeIssue("array", raw, []any{"include"}))
		} else {
			var values []json.RawMessage
			_ = json.Unmarshal(raw, &values)
			include := []string{}
			for i, value := range values {
				if queueJSONType(value) != "string" {
					issues = append(issues, operationTypeIssue("string", value, []any{"include", i}))
					continue
				}
				var item string
				_ = json.Unmarshal(value, &item)
				include = append(include, item)
			}
			options.Include = &include
		}
	}
	if e = hlsValidation(issues); e != nil {
		return e
	}
	job, e := s.futoJobs.Restore(r.Context(), id, snapshot, options)
	if e != nil {
		return futoIntegrationError(e, "Failed to restore snapshot")
	}
	writeJSON(w, 201, map[string]string{"jobId": job})
	return nil
}

// futoSnapshotListing 从已鉴权 r 校验原路径查询并读取实际快照节点，对 w 保留原 parent/path/items。
func (s *Server) futoSnapshotListing(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	snapshot, e := futoSnapshotParam(r, "snapshot")
	if e != nil {
		return e
	}
	path, e := futoListingPath(r)
	if e != nil {
		return e
	}
	value, e := s.futoJobs.SnapshotListing(r.Context(), id, snapshot, path)
	if e != nil {
		return futoIntegrationError(e, "Failed to get snapshot listing")
	}
	writeJSON(w, 200, value)
	return nil
}

// futoSnapshotList 在已鉴权 r 下读取真实仓库快照并返回原 snapshots 外壳，w 只接收实际结果。
func (s *Server) futoSnapshotList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	rows, e := s.futoJobs.Snapshots(r.Context(), id)
	if e != nil {
		return futoIntegrationError(e, "Failed to get snapshots")
	}
	writeJSON(w, 200, map[string]any{"snapshots": rows})
	return nil
}

// futoSnapshotPrune 由 r 的原字符串 id 创建真实任务；201 返回任务 ID，执行是否完成须另查任务状态。
func (s *Server) futoSnapshotPrune(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	job, e := s.futoJobs.Prune(r.Context(), id)
	if e != nil {
		return futoIntegrationError(e, "Failed to prune repository")
	}
	writeJSON(w, 201, map[string]string{"jobId": job})
	return nil
}

// futoSnapshotForget 使用 r 的原 id/snapshot 等待实际删除；成功对 w 写原 200 空正文，失败保留原异常类别。
func (s *Server) futoSnapshotForget(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoSnapshotParam(r, "id")
	if e != nil {
		return e
	}
	snapshot, e := futoSnapshotParam(r, "snapshot")
	if e != nil {
		return e
	}
	if e = s.futoJobs.Forget(r.Context(), id, snapshot); e != nil {
		return futoIntegrationError(e, "Failed to forget snapshot")
	}
	w.WriteHeader(200)
	return nil
}
