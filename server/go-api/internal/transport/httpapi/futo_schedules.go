package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoScheduleRoutes 注册原计划增删改查管理员/all 入口，计划定时器由进程生命周期独立驱动。
func (s *Server) futoScheduleRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/schedule", "all", true, s.futoScheduleList)
	s.route(r, "POST", "/api/futo-backups/schedule", "all", true, s.futoScheduleCreate)
	s.route(r, "PATCH", "/api/futo-backups/schedule/{id}", "all", true, s.futoScheduleUpdate)
	s.route(r, "DELETE", "/api/futo-backups/schedule/{id}", "all", true, s.futoScheduleDelete)
}

// futoScheduleList 在请求上下文下读取计划和默认值；actor 已过管理员门禁，错误使用原控制器固定文案。
func (s *Server) futoScheduleList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoSchedules.List(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get schedules")
	}
	writeJSON(w, 200, value)
	return nil
}

// futoScheduleBody 按原 DTO 声明顺序校验存在字段并剔除未知键；create 设置原默认 paused=false。
func futoScheduleBody(r *http.Request, create bool) (domain.FutoSchedulePatch, error) {
	body, e := passkeyObject(r)
	if e != nil {
		return domain.FutoSchedulePatch{}, e
	}
	p := domain.FutoSchedulePatch{}
	issues := []domain.ValidationIssue{}
	for _, key := range []string{"name", "paused", "cron", "repositories"} {
		raw, present := body[key]
		if !present && (!create || key == "paused") {
			if create && key == "paused" {
				value := false
				p.Paused = &value
			}
			continue
		}
		path := []any{key}
		switch key {
		case "name", "cron":
			if queueJSONType(raw) != "string" {
				issues = append(issues, operationTypeIssue("string", raw, path))
				continue
			}
			var value string
			_ = json.Unmarshal(raw, &value)
			if key == "name" {
				p.Name = &value
			} else {
				p.Cron = &value
				if _, e := domain.ParseFutoCron(value); e != nil {
					issues = append(issues, domain.ValidationIssue{Code: "custom", JSONPath: path, Message: "Invalid cron expression"})
				}
			}
		case "paused":
			if queueJSONType(raw) != "boolean" {
				issues = append(issues, operationTypeIssue("boolean", raw, path))
				continue
			}
			var value bool
			_ = json.Unmarshal(raw, &value)
			p.Paused = &value
		case "repositories":
			if queueJSONType(raw) != "array" {
				issues = append(issues, operationTypeIssue("array", raw, path))
				continue
			}
			var items []json.RawMessage
			_ = json.Unmarshal(raw, &items)
			values := make([]string, 0, len(items))
			for index, item := range items {
				if queueJSONType(item) != "string" {
					issues = append(issues, operationTypeIssue("string", item, []any{key, index}))
					continue
				}
				var value string
				_ = json.Unmarshal(item, &value)
				values = append(values, value)
			}
			p.Repositories = &values
		}
	}
	return p, hlsValidation(issues)
}

// futoScheduleID 返回路由已解码的原通用UUID参数，保留z.uuid明细，不再次解释百分号转义。
func futoScheduleID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !presetUUIDPattern.MatchString(id) {
		return "", hlsValidation([]domain.ValidationIssue{{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/" + presetUUIDPattern.String() + "/", Path: []string{"id"}, Message: "Invalid UUID"}})
	}
	return id, nil
}

// futoScheduleCreate 保存真实计划并注册时钟，返回原 201 schedule 外壳；部分写入错误不伪称回滚。
func (s *Server) futoScheduleCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	p, e := futoScheduleBody(r, true)
	if e != nil {
		return e
	}
	value, e := s.futoSchedules.Create(r.Context(), p)
	if e != nil {
		return futoIntegrationError(e, "Failed to create schedule")
	}
	writeJSON(w, 201, map[string]any{"schedule": value})
	return nil
}

// futoScheduleUpdate 校验原 partial DTO 后更新持久化及本代时钟，不放宽集成管理的计划限制。
func (s *Server) futoScheduleUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoScheduleID(r)
	if e != nil {
		return e
	}
	p, e := futoScheduleBody(r, false)
	if e != nil {
		return e
	}
	value, e := s.futoSchedules.Update(r.Context(), id, p)
	if e != nil {
		return futoIntegrationError(e, "Failed to update schedule")
	}
	writeJSON(w, 200, map[string]any{"schedule": value})
	return nil
}

// futoScheduleDelete 删除原计划及定时登记，保持原 200 空正文和未知计划错误。
func (s *Server) futoScheduleDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := futoScheduleID(r)
	if e != nil {
		return e
	}
	if e = s.futoSchedules.Delete(r.Context(), id); e != nil {
		return futoIntegrationError(e, "Failed to remove schedule")
	}
	w.WriteHeader(200)
	return nil
}
