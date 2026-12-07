package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
)

// getPipelinePolicy 在管理员 queue.read 门禁后返回真实配置、原队列顺序及独立暂停记录。
func (s *Server) getPipelinePolicy(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.manualJobs.PipelinePolicy(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get policy")
	}
	writeJSON(w, 200, value)
	return nil
}

// pipelineMode 按原无强制转换的枚举 DTO 校验 r；丢弃未知键，缺失正文保留 undefined 类型问题。
func pipelineMode(r *http.Request) (string, error) {
	var raw []byte
	var e error
	if r.Body != nil {
		raw, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
		if e != nil {
			return "", e
		}
	}
	if len(raw) > 10*1024*1024 {
		return "", &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	if queueJSONType(raw) != "object" {
		return "", queueTypeIssue("object", queueJSONType(raw), []string{})
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return "", invalidBody()
	}
	var mode string
	_ = json.Unmarshal(object["mode"], &mode)
	if !oneOf(mode, "temporary", "persistent", "resume") {
		return "", hlsValidation([]domain.ValidationIssue{operationEnumIssue([]string{"temporary", "persistent", "resume"}, []any{"mode"})})
	}
	return mode, nil
}

// commandPipeline 应用管理员 queue.update 命令；正文与路径分别校验，成功返回完整策略，保持非照片队列业务拒绝。
func (s *Server) commandPipeline(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	mode, e := pipelineMode(r)
	if e != nil {
		return e
	}
	name := chi.URLParam(r, "name")
	if e = queueNameValidation(name); e != nil {
		return e
	}
	value, e := s.manualJobs.PipelineCommand(r.Context(), name, mode)
	if e != nil {
		return futoIntegrationError(e, "Failed to command")
	}
	writeJSON(w, 200, value)
	return nil
}
