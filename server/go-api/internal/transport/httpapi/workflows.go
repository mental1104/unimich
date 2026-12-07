package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// workflowRoutes 注册原九个工作流入口，triggers 仅需登录而不要求额外 scope。
func (s *Server) workflowRoutes(r chi.Router) {
	s.route(r, "POST", "/api/workflows", "workflow.create", false, s.workflowCreate)
	s.route(r, "GET", "/api/workflows", "workflow.read", false, s.workflowSearch)
	s.route(r, "GET", "/api/workflows/triggers", "", false, s.workflowTriggers)
	s.route(r, "GET", "/api/workflows/{id}", "workflow.read", false, s.workflowGet)
	s.route(r, "GET", "/api/workflows/{id}/share", "workflow.read", false, s.workflowShare)
	s.route(r, "PUT", "/api/workflows/{id}", "workflow.update", false, s.workflowUpdate)
	s.route(r, "PATCH", "/api/workflows/{id}", "workflow.update", false, s.workflowUpdate)
	s.route(r, "DELETE", "/api/workflows/{id}", "workflow.delete", false, s.workflowDelete)
	s.route(r, "GET", "/api/workflows/{id}/logs", "workflow.logs", false, s.workflowLogs)
}

// workflowTrigger 校验原四个触发器字符串，拒绝拼写或大小写变体。
func workflowTrigger(value string) bool {
	for _, trigger := range application.WorkflowTriggers() {
		if value == trigger {
			return true
		}
	}
	return false
}

// workflowDTO 将 row 的公开字段和原顺序 steps 输出，时间统一为 JS 毫秒格式，隐藏方法 FK。
func workflowDTO(row domain.Workflow) map[string]any {
	return map[string]any{"id": row.ID, "name": row.Name, "description": row.Description, "trigger": row.Trigger, "enabled": row.Enabled, "logging": row.Logging, "createdAt": dateTime(row.CreatedAt), "updatedAt": dateTime(row.UpdatedAt), "steps": row.Steps}
}

// parseWorkflow 验证 raw 的 create/update 字段；显式 null 只允许 name/description 和步骤 config，空 update 保留源无操作语义。
func parseWorkflow(raw map[string]json.RawMessage, create bool) (domain.WorkflowWrite, error) {
	input := domain.WorkflowWrite{}
	if create {
		if e := requiredInput(raw, inputRequirement{Name: "trigger", Choices: []string{"AssetCreate", "AssetMetadataExtraction", "AssetOcrExtraction", "AssetTagged"}}); e != nil {
			return input, e
		}
	}
	if raw == nil {
		return input, invalidBody()
	}
	for field, value := range raw {
		switch field {
		case "trigger":
			var trigger string
			if json.Unmarshal(value, &trigger) != nil || !workflowTrigger(trigger) {
				return input, invalidBody()
			}
			input.Trigger = &trigger
		case "name", "description":
			var text *string
			if json.Unmarshal(value, &text) != nil {
				return input, invalidBody()
			}
			if field == "name" {
				input.SetName = true
				input.Name = text
			} else {
				input.SetDescription = true
				input.Description = text
			}
		case "enabled", "logging":
			var flag bool
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &flag) != nil {
				return input, invalidBody()
			}
			if field == "enabled" {
				input.Enabled = &flag
			} else {
				input.Logging = &flag
			}
		case "steps":
			var items []map[string]json.RawMessage
			if json.Unmarshal(value, &items) != nil || items == nil {
				return input, invalidBody()
			}
			steps := make([]domain.WorkflowStep, 0, len(items))
			for _, item := range items {
				var method string
				if bytes.Equal(bytes.TrimSpace(item["method"]), []byte("null")) || json.Unmarshal(item["method"], &method) != nil {
					return input, invalidBody()
				}
				config, ok := item["config"]
				if !ok {
					return input, invalidBody()
				}
				if !bytes.Equal(bytes.TrimSpace(config), []byte("null")) {
					var object map[string]json.RawMessage
					if json.Unmarshal(config, &object) != nil || object == nil {
						return input, invalidBody()
					}
				}
				enabled := true
				if value, ok := item["enabled"]; ok {
					if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &enabled) != nil {
						return input, invalidBody()
					}
				}
				steps = append(steps, domain.WorkflowStep{Method: method, Config: config, Enabled: enabled})
			}
			input.Steps = &steps
		}
	}
	if create && input.Trigger == nil {
		return input, invalidBody()
	}
	return input, nil
}

// workflowCreate 校验 actor/r 的完整 DTO 后持久化，w 返回原创建响应的空 steps 及 201。
func (s *Server) workflowCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	input, e := parseWorkflow(raw, true)
	if e != nil {
		return e
	}
	row, e := s.workflows.Create(r.Context(), actor, input)
	if e != nil {
		return e
	}
	writeJSON(w, 201, workflowDTO(row))
	return nil
}

// workflowUpdate 验证 actor/r 的已声明字段并原子更新父记录/步骤，w 返回实际持久化的完整 DTO。
func (s *Server) workflowUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var raw map[string]json.RawMessage
	if e = decode(r, &raw); e != nil {
		return e
	}
	input, e := parseWorkflow(raw, false)
	if e != nil {
		return e
	}
	row, e := s.workflows.Update(r.Context(), actor, id, input)
	if e != nil {
		return e
	}
	writeJSON(w, 200, workflowDTO(row))
	return nil
}

// workflowGet 向 w 输出 actor 对 r/id 有权读取的完整工作流。
func (s *Server) workflowGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	row, e := s.workflows.Get(r.Context(), actor, id, "workflow.read")
	if e != nil {
		return e
	}
	writeJSON(w, 200, workflowDTO(row))
	return nil
}

// workflowShare 返回 actor/r 的可移植配置；源 enabled=true 省略，false 必须保留，父 enabled/logging/IDs 均不输出。
func (s *Server) workflowShare(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	row, e := s.workflows.Get(r.Context(), actor, id, "workflow.read")
	if e != nil {
		return e
	}
	steps := make([]map[string]any, 0, len(row.Steps))
	for _, step := range row.Steps {
		item := map[string]any{"method": step.Method, "config": step.Config}
		if !step.Enabled {
			item["enabled"] = false
		}
		steps = append(steps, item)
	}
	writeJSON(w, 200, map[string]any{"trigger": row.Trigger, "name": row.Name, "description": row.Description, "steps": steps})
	return nil
}

// workflowSearch 校验 actor/r 的原查询 DTO；name/description 被源仓库忽略，enabled/logging 的 z.boolean 不接受查询字符串。
func (s *Server) workflowSearch(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.WorkflowQuery{}
	for _, field := range []string{"id", "trigger", "name", "description", "enabled", "logging"} {
		values, ok := r.URL.Query()[field]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		value := values[0]
		switch field {
		case "id":
			if !validID(value) {
				return invalidBody()
			}
			query.ID = &value
		case "trigger":
			if !workflowTrigger(value) {
				return invalidBody()
			}
			query.Trigger = &value
		case "enabled", "logging":
			return invalidBody()
		}
	}
	rows, e := s.workflows.Search(r.Context(), actor, query)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, workflowDTO(row))
	}
	writeJSON(w, 200, out)
	return nil
}

// workflowTriggers 对已认证 actor/r 返回原 triggerMap 顺序，w 不要求插件或工作流存在。
func (s *Server) workflowTriggers(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	out := make([]map[string]any, 0, 4)
	for _, trigger := range application.WorkflowTriggers() {
		out = append(out, map[string]any{"trigger": trigger, "types": []string{"AssetV1"}})
	}
	writeJSON(w, 200, out)
	return nil
}

// workflowDelete 授权 actor/r 后删除该工作流及原 FK 子记录，w 返回无正文 204。
func (s *Server) workflowDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.workflows.Delete(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// workflowLogs 校验 actor/r 的结果、ISO 截止时间和正整数上限，w 只输出原 worker 的真实运行记录。
func (s *Server) workflowLogs(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	query := domain.WorkflowLogQuery{Limit: 50}
	for _, field := range []string{"result", "before", "limit"} {
		values, ok := r.URL.Query()[field]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		value := values[0]
		switch field {
		case "result":
			if value != "completed" && value != "halted" && value != "error" {
				return invalidBody()
			}
			query.Result = &value
		case "before":
			date, e := time.Parse(time.RFC3339Nano, value)
			if e != nil {
				return invalidBody()
			}
			query.Before = &date
		case "limit":
			number, e := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if e != nil || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < 1 || number > 9007199254740991 {
				return invalidBody()
			}
			query.Limit = int64(number)
		}
	}
	rows, e := s.workflows.Logs(r.Context(), actor, id, query)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, entry := range rows {
		item := map[string]any{"id": entry.ID, "at": dateTime(entry.CreatedAt), "result": entry.Result}
		if entry.TriggerDataID != nil {
			item["triggerDataId"] = *entry.TriggerDataID
		}
		if entry.Step != nil {
			item["lastStep"] = entry.Step
		}
		out = append(out, item)
	}
	writeJSON(w, 200, out)
	return nil
}
