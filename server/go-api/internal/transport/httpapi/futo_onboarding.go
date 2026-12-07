package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoOnboardingRoutes 接入实际启动状态、恢复密钥和确认操作，全部保持原 Immich 外层管理员/all 门禁。
func (s *Server) futoOnboardingRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/support-mode", "all", true, s.futoSupportStatus)
	s.route(r, "PUT", "/api/futo-backups/support-mode", "all", true, s.futoUpdateSupport)
	s.route(r, "GET", "/api/futo-backups/onboarding", "all", true, s.futoOnboardingStatus)
	s.route(r, "GET", "/api/futo-backups/onboarding/recovery-key", "all", true, s.futoCurrentRecoveryKey)
	s.route(r, "PUT", "/api/futo-backups/onboarding/recovery-key", "all", true, s.futoImportRecoveryKey)
	s.route(r, "POST", "/api/futo-backups/onboarding/recovery-key", "all", true, s.futoConfirmRecoveryKey)
	s.route(r, "POST", "/api/futo-backups/onboarding/skip", "all", true, s.futoSkipExtra)
	s.route(r, "POST", "/api/futo-backups/onboarding/telemetry", "all", true, s.futoEnableTelemetry)
	s.route(r, "POST", "/api/futo-backups/onboarding/restore/continue", "all", true, s.futoContinueRestore)
	s.route(r, "POST", "/api/futo-backups/onboarding/report-error", "all", true, s.futoReportBootstrapError)
	s.route(r, "POST", "/api/futo-backups/debug/reset", "all", true, s.futoResetDevelopment)
}

// futoReportBootstrapError 经原管理员/all 门禁后异步请求上报；无 DTO，返回 201 空正文且不更改同意设置。
func (s *Server) futoReportBootstrapError(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	s.futoOnboarding.ReportError()
	w.WriteHeader(201)
	return nil
}

// futoResetDevelopment 只在原开发环境执行真实状态重建；生产环境保持原 400，未知失败保持原通用 500。
func (s *Server) futoResetDevelopment(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.futoOnboarding.ResetDevelopment(r.Context()); e != nil {
		return e
	}
	w.WriteHeader(201)
	return nil
}

// futoOnboardingStatus 返回真实启动结果；保留原拦截器的方法名错误消息。
func (s *Server) futoOnboardingStatus(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoOnboarding.Status(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to onboarding status")
	}
	writeJSON(w, 200, value)
	return nil
}

// futoCurrentRecoveryKey 在管理员门禁后返回原恢复字段，不将密钥加入错误文案。
func (s *Server) futoCurrentRecoveryKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoOnboarding.RecoveryKey(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to current recovery key")
	}
	writeJSON(w, 200, value)
	return nil
}

// futoImportRecoveryKey 验证必需字符串 recoveryKey 并剔除未知字段；成功原 PUT 返回 200 空正文。
func (s *Server) futoImportRecoveryKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["recoveryKey"]
	if queueJSONType(raw) != "string" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", raw, []any{"recoveryKey"})})
	}
	var key string
	_ = json.Unmarshal(raw, &key)
	if e = s.futoOnboarding.ImportRecoveryKey(r.Context(), key); e != nil {
		return futoIntegrationError(e, "Failed to import recovery key")
	}
	w.WriteHeader(200)
	return nil
}

// futoConfirmRecoveryKey 保存确认标志；按原无 DTO 控制器忽略 body，但全局 JSON 语法门禁仍生效。
func (s *Server) futoConfirmRecoveryKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.futoOnboarding.ConfirmKey(r.Context()); e != nil {
		return futoIntegrationError(e, "Failed to confirm recovery key")
	}
	w.WriteHeader(201)
	return nil
}

// futoSkipExtra 记录可选引导跳过，返回原 201 空正文，不修改媒体或计划。
func (s *Server) futoSkipExtra(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.futoOnboarding.SkipExtra(r.Context()); e != nil {
		return futoIntegrationError(e, "Failed to skip onboarding extra config")
	}
	w.WriteHeader(201)
	return nil
}

// futoEnableTelemetry 保存用户请求的原遥测同意，再由生命周期适配器异步上报，返回 201 空正文。
func (s *Server) futoEnableTelemetry(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.futoOnboarding.EnableTelemetry(r.Context()); e != nil {
		return futoIntegrationError(e, "Failed to enable telemetry")
	}
	w.WriteHeader(201)
	return nil
}

// futoContinueRestore 只清除已结束恢复的等待提示，不把该确认动作冒充真正恢复任务。
func (s *Server) futoContinueRestore(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoOnboarding.ContinueRestore(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to continue after restore")
	}
	writeJSON(w, 201, value)
	return nil
}
