package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// MaintenanceFuto 借用同一维护服务代的备份用例；生命周期由 app 持有，HTTP 不关闭执行器。
type MaintenanceFuto struct {
	Jobs           *application.FutoJobs
	Onboarding     *application.FutoOnboarding
	Filesystem     *application.FutoFilesystem
	Schedules      *application.FutoSchedules
	Repositories   *application.FutoRepositories
	Integrations   *application.FutoIntegrations
	Backends       *application.FutoBackends
	Configuration  *application.FutoConfiguration
	Authentication *application.FutoAuth
}

// maintenanceFutoRoutes 在 r 接入原维护模块仍可用的备份控制器；route 统一校验维护 Cookie。
func (s *Server) maintenanceFutoRoutes(r chi.Router, f MaintenanceFuto) {
	s.futoJobs = f.Jobs
	s.futoOnboarding = f.Onboarding
	s.futoFilesystem = f.Filesystem
	s.futoSchedules = f.Schedules
	s.futoRepositories = f.Repositories
	s.futoIntegrations = f.Integrations
	s.futoBackends = f.Backends
	s.futoConfig = f.Configuration
	s.futoAuth = f.Authentication
	s.futoConfigRoutes(r)
	s.futoBackendRoutes(r)
	s.futoIntegrationRoutes(r)
	s.futoScheduleRoutes(r)
	s.futoFilesystemRoutes(r)
	s.futoOnboardingRoutes(r)
	s.futoJobRoutes(r)
	s.futoRepositoryRoutes(r)
	s.futoAuthRoutes(r)
}

// futoStartIntegrationRollback 保留原字符串 DTO 与未知键剔除；backupFileName 原钩子忽略，数据库文件由快照标签决定。
// 此入口的原 Cookie 仅有 Path=/，不能改为普通维护登录的一天 HttpOnly Cookie。
func (s *Server) futoStartIntegrationRollback(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	issues := []domain.ValidationIssue{}
	values := map[string]string{}
	for _, key := range []string{"repositoryId", "snapshotId", "backupFileName"} {
		raw, present := body[key]
		if !present && key == "backupFileName" {
			continue
		}
		if queueJSONType(raw) != "string" {
			issues = append(issues, operationTypeIssue("string", raw, []any{key}))
			continue
		}
		var value string
		_ = json.Unmarshal(raw, &value)
		values[key] = value
	}
	if e = hlsValidation(issues); e != nil {
		return e
	}
	if s.maintenance.Active() {
		return &domain.Fault{Kind: domain.Invalid, Message: "Immich integration is not enabled."}
	}
	token, e := s.maintenance.StartFutoRollback(r.Context(), values["repositoryId"], values["snapshotId"])
	if e != nil {
		return futoIntegrationError(e, "Failed to start immich rollback")
	}
	http.SetCookie(w, &http.Cookie{Name: "immich_maintenance_token", Value: token, Path: "/"})
	w.WriteHeader(201)
	return nil
}
