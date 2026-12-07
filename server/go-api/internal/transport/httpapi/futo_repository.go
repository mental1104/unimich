package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"net/url"
	"strings"
)

// futoRepositoryRoutes 注册真实仓库创建/查询/更新，不把尚未迁移的备份任务伪装成功。
func (s *Server) futoRepositoryRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/repository", "all", true, s.futoListRepositories)
	s.route(r, "POST", "/api/futo-backups/repository", "all", true, s.futoCreateRepository)
	s.route(r, "PATCH", "/api/futo-backups/repository/{id}", "all", true, s.futoUpdateRepository)
	s.route(r, "DELETE", "/api/futo-backups/repository/{id}", "all", true, s.futoDeleteRepository)
	s.route(r, "POST", "/api/futo-backups/repository/{id}/sync-deletion", "all", true, s.futoSyncRepositoryDeletion)
	s.route(r, "PUT", "/api/futo-backups/repository/{id}/backend", "all", true, s.futoReconfigureRepository)
}

// futoRepositoryBody 解析原创建/partial DTO，按 Zod 声明顺序收集错误并剔除未知字段。
func futoRepositoryBody(r *http.Request, create bool) (domain.FutoRepositoryUpdate, error) {
	body, e := passkeyObject(r)
	if e != nil {
		return domain.FutoRepositoryUpdate{}, e
	}
	dto := domain.FutoRepositoryUpdate{}
	issues := []domain.ValidationIssue{}
	for _, key := range []string{"name", "worm", "site"} {
		raw, exists := body[key]
		if key == "site" && !create {
			continue
		}
		required := create && key != "site"
		if !exists && !required {
			continue
		}
		expected := "string"
		if key == "worm" {
			expected = "boolean"
		}
		if queueJSONType(raw) != expected {
			issues = append(issues, operationTypeIssue(expected, raw, []any{key}))
			continue
		}
		if key == "worm" {
			var v bool
			_ = json.Unmarshal(raw, &v)
			dto.Worm = &v
		} else {
			var v string
			_ = json.Unmarshal(raw, &v)
			if key == "name" {
				dto.Name = &v
			} else {
				dto.Site = &v
			}
		}
	}
	if raw, exists := body["paths"]; exists {
		if queueJSONType(raw) != "array" {
			issues = append(issues, operationTypeIssue("array", raw, []any{"paths"}))
		} else {
			var items []json.RawMessage
			_ = json.Unmarshal(raw, &items)
			values := []string{}
			for i, item := range items {
				if queueJSONType(item) != "string" {
					issues = append(issues, operationTypeIssue("string", item, []any{"paths", i}))
					continue
				}
				var value string
				_ = json.Unmarshal(item, &value)
				values = append(values, value)
			}
			dto.Paths = &values
		}
	}
	if raw, exists := body["retentionPolicy"]; exists {
		var invalid []domain.ValidationIssue
		dto.RetentionPolicy, invalid = futoRetentionPolicy(raw)
		issues = append(issues, invalid...)
	}
	return dto, hlsValidation(issues)
}

// futoListRepositories 返回真实远端与本地配置合并结果，未知依赖错误使用原控制器文案。
func (s *Server) futoListRepositories(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.futoRepositories.List(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get repositories")
	}
	writeJSON(w, 200, struct {
		Repositories []json.RawMessage `json:"repositories"`
	}{rows})
	return nil
}

// futoCreateRepository 只在真实加密初始化和原持久化阶段完成后返回 201，保留原 backend 查询语义。
func (s *Server) futoCreateRepository(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	dto, e := futoRepositoryBody(r, true)
	if e != nil {
		return e
	}
	backend, e := futoRepositoryBackendQuery(r)
	if e != nil {
		return futoIntegrationError(e, "Failed to create repository")
	}
	value, e := s.futoRepositories.Create(r.Context(), backend, dto)
	if e != nil {
		return futoIntegrationError(e, "Failed to create repository")
	}
	writeJSON(w, 201, struct {
		Repository json.RawMessage `json:"repository"`
	}{value})
	return nil
}

// futoUpdateRepository 保留原非 UUID 参数门禁及 PATCH 顺序，远端先写的失败不伪称已回滚。
func (s *Server) futoUpdateRepository(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	dto, e := futoRepositoryBody(r, false)
	if e != nil {
		return e
	}
	backend, e := futoRepositoryBackendQuery(r)
	if e != nil {
		return futoIntegrationError(e, "Failed to update repository")
	}
	id := chi.URLParam(r, "id")
	value, e := s.futoRepositories.Update(r.Context(), id, backend, dto)
	if e != nil {
		return futoIntegrationError(e, "Failed to update repository")
	}
	writeJSON(w, 200, struct {
		Repository json.RawMessage `json:"repository"`
	}{value})
	return nil
}

// futoRepositoryBackendQuery 保留重复 backend 的原 UUID 错误，以及原查询解析器对分号/坏转义的处理。
// URL.Query 会丢弃这些非法字段，进而误选默认后端写入；这里保留非空原值，让原 UUID 查询拒绝。
func futoRepositoryBackendQuery(r *http.Request) (string, error) {
	values := []string{}
	for _, part := range strings.Split(r.URL.RawQuery, "&") {
		key, value, _ := strings.Cut(part, "=")
		decoded, e := url.QueryUnescape(key)
		if e != nil || decoded != "backend" {
			continue
		}
		decoded, e = url.QueryUnescape(value)
		if e != nil {
			decoded = value
		}
		values = append(values, decoded)
	}
	if len(values) > 1 {
		return "", &domain.Fault{Kind: domain.Internal}
	}
	if len(values) == 0 {
		return "", nil
	}
	return values[0], nil
}

// futoRepositoryID 使用路由已解码的原参数，不重复解码、不提前拒绝原数据库会报错的非UUID值。
func futoRepositoryID(r *http.Request) (string, error) {
	return chi.URLParam(r, "id"), nil
}

// futoDeleteRepository 返回原 200 空正文；只删除本地登记，不删除后端的快照文件。
func (s *Server) futoDeleteRepository(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoRepositoryID(r)
	if e != nil {
		return e
	}
	if e = s.futoRepositories.Delete(r.Context(), id); e != nil {
		return futoIntegrationError(e, "Failed to delete repository")
	}
	w.WriteHeader(200)
	return nil
}

// futoSyncRepositoryDeletion 只在远端明确 404 或本地已缺失时返回 deleted:true。
func (s *Server) futoSyncRepositoryDeletion(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoRepositoryID(r)
	if e != nil {
		return e
	}
	deleted, e := s.futoRepositories.SyncDeletion(r.Context(), id)
	if e != nil {
		return futoIntegrationError(e, "Failed to sync repository deletion")
	}
	writeJSON(w, 201, struct {
		Deleted bool `json:"deleted"`
	}{deleted})
	return nil
}

// futoReconfigureRepository 校验原必需字符串 backendId，保留空字符串和非法 UUID 的原依赖错误。
func (s *Server) futoReconfigureRepository(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["backendId"]
	if queueJSONType(raw) != "string" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", raw, []any{"backendId"})})
	}
	var backend string
	_ = json.Unmarshal(raw, &backend)
	id, e := futoRepositoryID(r)
	if e != nil {
		return e
	}
	value, e := s.futoRepositories.Reconfigure(r.Context(), id, backend)
	if e != nil {
		return futoIntegrationError(e, "Failed to reconfigure repository primary backend")
	}
	writeJSON(w, 200, struct {
		Repository json.RawMessage `json:"repository"`
	}{value})
	return nil
}

// futoRetentionPolicy 校验共享原保留策略，剔除未知键并保留 null；返回原声明顺序的 Zod 明细。
func futoRetentionPolicy(raw json.RawMessage) (json.RawMessage, []domain.ValidationIssue) {
	var policy json.RawMessage
	issues := []domain.ValidationIssue{}
	switch queueJSONType(raw) {
	case "null":
		policy = json.RawMessage("null")
	case "object":
		var object map[string]json.RawMessage
		_ = json.Unmarshal(raw, &object)
		selected := json.RawMessage(`{}`)
		for _, key := range []string{"keepLast", "keepWithin", "keepWithinHourly", "keepWithinDaily", "keepWithinWeekly", "keepWithinMonthly", "keepWithinYearly"} {
			value, exists := object[key]
			if !exists {
				continue
			}
			if key == "keepLast" {
				number, invalid := futoInteger(value, []any{"retentionPolicy", key}, -9007199254740991, 9007199254740991)
				issues = append(issues, invalid...)
				if len(invalid) == 0 {
					value, _ = json.Marshal(number)
				}
			} else if queueJSONType(value) != "string" {
				issues = append(issues, operationTypeIssue("string", value, []any{"retentionPolicy", key}))
				continue
			}
			patch, _ := domain.FutoJSON(map[string]json.RawMessage{key: value})
			selected, _ = domain.MergeFutoJSON(selected, patch)
		}
		policy = selected
	default:
		issues = append(issues, operationTypeIssue("object", raw, []any{"retentionPolicy"}))
	}
	return policy, issues
}
