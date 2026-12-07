package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// futoIntegrationRoutes 注册配置和实际聚合状态；仓库配置与恢复流程另行接入。
func (s *Server) futoIntegrationRoutes(r chi.Router) {
	s.route(r, "GET", "/api/futo-backups/integrations", "all", true, s.futoGetIntegrations)
	s.route(r, "POST", "/api/futo-backups/integrations/immich", "all", true, s.futoConfigureIntegration)
	s.route(r, "POST", "/api/futo-backups/integrations/immich/rollback", "all", true, s.futoStartIntegrationRollback)
	s.route(r, "GET", "/api/futo-backups/integrations/immich/status", "all", true, s.futoIntegrationStatus)
	s.route(r, "POST", "/api/futo-backups/integrations/immich/database-dump/ignore-warning", "all", true, s.futoIgnoreDumpWarning)
	s.route(r, "POST", "/api/futo-backups/integrations/immich/database-dump", "all", true, s.futoConfigureDump)
}

// futoIntegrationStatus 返回真实聚合状态，依赖异常保留原控制器固定 500 文案。
func (s *Server) futoIntegrationStatus(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.futoIntegrations.Status(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get immich backup status")
	}
	writeJSON(w, 200, value)
	return nil
}

// futoIntegrationError 保留原已知 HTTP 异常，未知依赖错误使用原 ErrorInterceptor 方法名消息。
func futoIntegrationError(e error, message string) error {
	if e == nil {
		return nil
	}
	var f *domain.Fault
	if errors.As(e, &f) && f.Kind != domain.Internal {
		return e
	}
	return &domain.Fault{Kind: domain.Internal, Message: message}
}

// futoGetIntegrations 输出实际目录、有效库与现存集成；actor 已通过管理员门禁。
func (s *Server) futoGetIntegrations(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	v, e := s.futoIntegrations.Get(r.Context())
	if e != nil {
		return futoIntegrationError(e, "Failed to get integrations")
	}
	writeJSON(w, 200, v)
	return nil
}

// futoIgnoreDumpWarning 忽略 body 内容并返回原 201 空正文，全局 JSON 语法门禁仍生效。
func (s *Server) futoIgnoreDumpWarning(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.futoIntegrations.IgnoreWarning(r.Context()); e != nil {
		return futoIntegrationError(e, "Failed to ignore immich database dump warning")
	}
	w.WriteHeader(201)
	return nil
}

// futoConfigureDump 验证原 partial DTO，未知键剔除；min 错误仍保留原 Zod number origin。
func (s *Server) futoConfigureDump(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	patch := domain.FutoDatabaseDumpUpdate{}
	issues := []domain.ValidationIssue{}
	if raw, exists := body["enabled"]; exists {
		if queueJSONType(raw) != "boolean" {
			issues = append(issues, operationTypeIssue("boolean", raw, []any{"enabled"}))
		} else {
			var value bool
			_ = json.Unmarshal(raw, &value)
			patch.Enabled = &value
		}
	}
	if raw, exists := body["keepLastAmount"]; exists {
		value, invalid := futoInteger(raw, []any{"keepLastAmount"}, 1, 9007199254740991)
		issues = append(issues, invalid...)
		patch.KeepLastAmount = &value
	}
	if e := hlsValidation(issues); e != nil {
		return e
	}
	if e := s.futoIntegrations.ConfigureDatabaseDump(r.Context(), patch); e != nil {
		return futoIntegrationError(e, "Failed to configure immich database dump")
	}
	w.WriteHeader(201)
	return nil
}
