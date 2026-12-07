package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// emailTemplatePreview 按 r 的原 TemplateDto 验证字符串，再用 actor 已具的管理员 notification.create 权限渲染。
func (s *Server) emailTemplatePreview(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	value := body["template"]
	var custom string
	if json.Unmarshal(value, &custom) != nil || queueJSONType(value) != "string" {
		issue := operationTypeIssue("string", value, []any{"template"})
		// 原预览响应的错误字段顺序固定；与 HTML 一样逐字节对照，不通过重排规避差异。
		writeJSON(w, 400, struct {
			Message string               `json:"message"`
			Errors  []emailTemplateIssue `json:"errors"`
		}{"Validation failed", []emailTemplateIssue{{"string", "invalid_type", []string{"template"}, issue.Message}}})
		return nil
	}
	name := chi.URLParam(r, "name")
	html, e := s.emailPreviews.Preview(r.Context(), name, custom)
	if e != nil {
		return faceError(e, "Failed to get notification template admin")
	}
	writeJSON(w, 200, struct {
		Name string `json:"name"`
		HTML string `json:"html"`
	}{name, html})
	return nil
}

// emailTemplateIssue 保留原 TemplateDto 单字符串类型错误的字段顺序。
type emailTemplateIssue struct {
	Expected string   `json:"expected"`
	Code     string   `json:"code"`
	Path     []string `json:"path"`
	Message  string   `json:"message"`
}
