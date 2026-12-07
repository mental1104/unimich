package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoSupportStatus 在原管理员/all 门禁后返回实际配置，不把未知云能力伪装为可上传。
func (s *Server) futoSupportStatus(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoOnboarding.SupportStatus(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get support mode")
	}
	writeJSON(w, 200, value)
	return nil
}

// futoUpdateSupport 校验原三个必需字段、0..20 安全整数范围并剔除未知字段；拒绝时不得改写配置。
func (s *Server) futoUpdateSupport(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	issues := []domain.ValidationIssue{}
	runs, numericIssues := futoInteger(body["remainingRuns"], []any{"remainingRuns"}, 0, 20)
	issues = append(issues, numericIssues...)
	// 原 Zod 对超出安全整数范围的值继续执行 min/max；通用配置整数帮助器会提前返回，支持 DTO 补回第二条问题。
	if len(numericIssues) > 0 && numericIssues[0].Note != "" {
		yes, minimum, maximum := true, float64(0), float64(20)
		issue := domain.ValidationIssue{JSONPath: []any{"remainingRuns"}, Origin: "number", Inclusive: &yes}
		if runs < 0 {
			issue.Code = "too_small"
			issue.Minimum = &minimum
			issue.Message = "Too small: expected number to be >=0"
		} else {
			issue.Code = "too_big"
			issue.Maximum = &maximum
			issue.Message = "Too big: expected number to be <=20"
		}
		issues = append(issues, issue)
	}
	for _, key := range []string{"streamToFuto", "includePaths"} {
		if queueJSONType(body[key]) != "boolean" {
			issues = append(issues, operationTypeIssue("boolean", body[key], []any{key}))
		}
	}
	if len(issues) > 0 {
		return hlsValidation(issues)
	}
	dto := domain.FutoSupportSettings{RemainingRuns: int(runs)}
	_ = json.Unmarshal(body["streamToFuto"], &dto.StreamToFuto)
	_ = json.Unmarshal(body["includePaths"], &dto.IncludePaths)
	value, e := s.futoOnboarding.UpdateSupport(r.Context(), dto)
	if e != nil {
		return futoIntegrationError(e, "Failed to update support mode")
	}
	writeJSON(w, 200, value)
	return nil
}
