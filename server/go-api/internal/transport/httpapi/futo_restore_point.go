package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoRestoreFromPoint 校验原 r 的可选配置/include；backend 查询不添加 DTO 限制，任务真正执行时再解析。
// w 返回原 201 jobId 或活动恢复的 400，未知 target 等字段剔除，不改恢复目的地。
func (s *Server) futoRestoreFromPoint(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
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
	options := domain.FutoRestorePointOptions{}
	issues := []domain.ValidationIssue{}
	if raw, exists := body["yuccaConfig"]; exists {
		if queueJSONType(raw) != "string" {
			issues = append(issues, operationTypeIssue("string", raw, []any{"yuccaConfig"}))
		} else {
			var value string
			_ = json.Unmarshal(raw, &value)
			options.YuccaConfig = &value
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
	var backend json.RawMessage
	if values, exists := r.URL.Query()["backend"]; exists {
		if len(values) == 1 {
			backend, _ = json.Marshal(values[0])
		} else {
			backend, _ = json.Marshal(values)
		}
	}
	job, e := s.futoJobs.RestoreFromPoint(r.Context(), id, snapshot, backend, options)
	if e != nil {
		return futoIntegrationError(e, "Failed to restore from point")
	}
	writeJSON(w, 201, map[string]string{"jobId": job})
	return nil
}
