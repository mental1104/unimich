package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"regexp"
)

// passkeyBase64URL 保留原 Zod 的无填充格式及字节长度约束；空值由原后续业务规则决定。
var passkeyBase64URL = regexp.MustCompile(`^(?:[A-Za-z0-9_-]{4})*(?:[A-Za-z0-9_-]{2}|[A-Za-z0-9_-]{3})?$`)

// passkeyRoutes 注册原八个入口和公开 related-origins；注册的 permission=false 用空 scope 表示，仍必须认证。
func (s *Server) passkeyRoutes(r chi.Router) {
	s.route(r, "POST", "/api/passkeys/registration/start", "", false, s.passkeyRegistrationStart)
	s.route(r, "POST", "/api/passkeys/registration/finish", "", false, s.passkeyRegistrationFinish)
	r.Post("/api/passkeys/authentication/start", s.passkeyAuthenticationStart)
	r.Post("/api/passkeys/authentication/finish", s.passkeyAuthenticationFinish)
	s.route(r, "GET", "/api/passkeys", "passkey.read", false, s.passkeyList)
	s.route(r, "GET", "/api/passkeys/{id}", "passkey.read", false, s.passkeyGet)
	s.route(r, "PATCH", "/api/passkeys/{id}", "passkey.update", false, s.passkeyRename)
	s.route(r, "DELETE", "/api/passkeys/{id}", "passkey.delete", false, s.passkeyDelete)
	r.Get("/.well-known/webauthn", s.passkeyWellKnown)
}

// passkeyDTO 只返回原五项公开管理资料，公钥、认证器 ID、counter 与账号字段不会外泄。
func passkeyDTO(row domain.Passkey) map[string]any {
	return map[string]any{"id": row.ID, "name": row.Name, "createdAt": dateTime(row.CreatedAt), "updatedAt": dateTime(row.UpdatedAt), "usedAt": nullableDate(row.UsedAt)}
}

// passkeyRegistrationStart 保留原 session-only 与强制禁用顺序，不生成未获启用的挑战。
func (s *Server) passkeyRegistrationStart(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.passkeys.RegistrationStart(r.Context(), actor)
}

// passkeyObject 解码原对象边界，不替换未知 response 字段或吞掉原始认证器数据。
func passkeyObject(r *http.Request) (map[string]json.RawMessage, error) {
	var raw json.RawMessage
	if e := decode(r, &raw); e != nil {
		return nil, e
	}
	if queueJSONType(raw) != "object" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var body map[string]json.RawMessage
	_ = json.Unmarshal(raw, &body)
	return body, nil
}

// passkeyRegistrationFinish 校验可选 name 与必须存在的 unknown response，再执行原 session-only/禁用行为。
func (s *Server) passkeyRegistrationFinish(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	issues := []domain.ValidationIssue{}
	if raw, exists := body["name"]; exists && queueJSONType(raw) != "string" {
		issues = append(issues, operationTypeIssue("string", raw, []any{"name"}))
	}
	if _, exists := body["response"]; !exists {
		issues = append(issues, domain.ValidationIssue{Code: "invalid_type", Expected: "nonoptional", JSONPath: []any{"response"}, Message: "Invalid input: expected nonoptional, received undefined"})
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	return s.passkeys.RegistrationFinish(r.Context(), actor)
}

// passkeyAuthenticationStart 保留原公开禁用行为，Origin 不会在该门禁之前改变结果。
func (s *Server) passkeyAuthenticationStart(w http.ResponseWriter, r *http.Request) {
	writeError(w, s.passkeys.Authentication(r.Context()))
}

// passkeyString 检查 response 中的原 base64url 字符串，path 定位精确 DTO 字段，不回显输入数据。
func passkeyString(raw json.RawMessage, path []any) (string, []domain.ValidationIssue) {
	if queueJSONType(raw) != "string" {
		return "", []domain.ValidationIssue{operationTypeIssue("string", raw, path)}
	}
	var text string
	_ = json.Unmarshal(raw, &text)
	if !passkeyBase64URL.MatchString(text) {
		return "", []domain.ValidationIssue{{Code: "invalid_format", Format: "base64url", JSONPath: path, Message: "Invalid base64url-encoded string"}}
	}
	return text, nil
}

// validatePasskeyAuthentication 保留原 response.id 与 response.response.userHandle 的 loose-object 校验，不提前要求其他签名字段。
func validatePasskeyAuthentication(r *http.Request) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["response"]
	if queueJSONType(raw) != "object" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{"response"})})
	}
	var outer map[string]json.RawMessage
	_ = json.Unmarshal(raw, &outer)
	_, issues := passkeyString(outer["id"], []any{"response", "id"})
	nested := outer["response"]
	if queueJSONType(nested) != "object" {
		issues = append(issues, operationTypeIssue("object", nested, []any{"response", "response"}))
	} else {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(nested, &fields)
		if value, exists := fields["userHandle"]; exists {
			_, more := passkeyString(value, []any{"response", "response", "userHandle"})
			issues = append(issues, more...)
		}
	}
	return hlsValidation(issues)
}

// passkeyAuthenticationFinish 先执行原 DTO，再执行全局禁用门禁，不伪造凭据校验或登录成功。
func (s *Server) passkeyAuthenticationFinish(w http.ResponseWriter, r *http.Request) {
	e := validatePasskeyAuthentication(r)
	if e == nil {
		e = s.passkeys.Authentication(r.Context())
	}
	writeError(w, e)
}

// passkeyList 校验可选 id 查询并限定 actor 本人；其他查询字段按原 schema 忽略。
func (s *Server) passkeyList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var id *string
	if values, exists := r.URL.Query()["id"]; exists {
		if len(values) != 1 {
			return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", json.RawMessage(`[]`), []any{"id"})})
		}
		if !validID(values[0]) {
			return hlsValidation([]domain.ValidationIssue{operationUUIDIssue([]any{"id"})})
		}
		id = &values[0]
	}
	rows, e := s.passkeys.List(r.Context(), actor, id)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, passkeyDTO(row))
	}
	writeJSON(w, 200, out)
	return nil
}

// passkeyGet 保留原 v4 path 校验与 owner 错误；管理员不自动可读其他人的凭据。
func (s *Server) passkeyGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	row, e := s.passkeys.Get(r.Context(), actor, chi.URLParam(r, "id"), "passkey.read")
	if e != nil {
		return e
	}
	writeJSON(w, 200, passkeyDTO(row))
	return nil
}

// passkeyRename 要求 name 显式提供，允许 null 而拒绝空字符串；成功返回实际数据库触发器更新时间。
func (s *Server) passkeyRename(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["name"]
	var name *string
	if string(raw) != "null" {
		if queueJSONType(raw) != "string" {
			issues := []domain.ValidationIssue{operationTypeIssue("string", raw, []any{"name"})}
			// 冻结 Zod 的字符串 min(1) 也对空数组追加长度错误；保留该既有错误列表，不把它简化成单项类型错误。
			if queueJSONType(raw) == "array" {
				var values []json.RawMessage
				_ = json.Unmarshal(raw, &values)
				if len(values) == 0 {
					minimum, yes := float64(1), true
					issues = append(issues, domain.ValidationIssue{Origin: "array", Code: "too_small", Minimum: &minimum, Inclusive: &yes, JSONPath: []any{"name"}, Message: "Too small: expected array to have >=1 items"})
				}
			}
			return hlsValidation(issues)
		}
		var value string
		_ = json.Unmarshal(raw, &value)
		if value == "" {
			minimum, yes := float64(1), true
			return hlsValidation([]domain.ValidationIssue{{Origin: "string", Code: "too_small", Minimum: &minimum, Inclusive: &yes, JSONPath: []any{"name"}, Message: "Too small: expected string to have >=1 characters"}})
		}
		name = &value
	}
	row, e := s.passkeys.Rename(r.Context(), actor, chi.URLParam(r, "id"), name)
	if e != nil {
		return e
	}
	writeJSON(w, 200, passkeyDTO(row))
	return nil
}

// passkeyDelete 在原 owner 检查后删除凭据，返回无正文 204，不撤销已有登录会话。
func (s *Server) passkeyDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	if e := s.passkeys.Delete(r.Context(), actor, chi.URLParam(r, "id")); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// passkeyWellKnown 公开返回原 related-origins；disabled 或无主域名保持 404。
func (s *Server) passkeyWellKnown(w http.ResponseWriter, r *http.Request) {
	writeError(w, s.passkeys.WellKnown(r.Context()))
}
