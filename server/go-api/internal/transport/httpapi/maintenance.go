package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/observability"
	"net/http"
	"strings"
	"time"
)

// maintenanceRoutes 为正常模式注册真实控制入口；进入后由 app 重建成 NewMaintenance 的独立路由表。
func (s *Server) maintenanceRoutes(r chi.Router) {
	r.Get("/api/admin/maintenance/status", s.maintenanceStatus)
	r.Post("/api/admin/maintenance/login", s.maintenanceLogin)
	r.Post("/api/admin/database-backups/start-restore", s.maintenanceRestoreSetup)
	s.route(r, "GET", "/api/admin/maintenance/detect-install", "maintenance", true, s.maintenanceDetect)
	s.route(r, "POST", "/api/admin/maintenance", "maintenance", true, s.maintenanceSet)
}

// NewMaintenance 仅装配原维护控制器的 HTTP 表；普通身份接口不存在，受保护文件仅接受独立维护 Cookie。
// maintenance/backups 借用应用用例，不关闭连接；普通服务的 worker、队列和身份模块不在本表中初始化。
func NewMaintenance(maintenance *application.Maintenance, backups *application.DatabaseBackups, futo ...MaintenanceFuto) http.Handler {
	s := &Server{maintenance: maintenance, backups: backups}
	r := chi.NewRouter()
	r.Use(observability.RouteTemplate)
	r.Use(jsonBodyGuard)
	r.Use(expressRouteDefaults)
	// 维护控制器同样沿用Express的隐式HEAD，不改变显式文件HEAD路由。
	r.Use(middleware.GetHead)
	r.Use(photoEditResponses)
	if len(futo) > 0 {
		s.maintenanceFutoRoutes(r, futo[0])
	}
	r.Get("/api/server/ping", s.ping)
	r.Get("/api/server/version", s.version)
	r.Get("/api/server/config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]bool{"maintenanceMode": true})
	})
	r.Get("/api/admin/maintenance/status", s.maintenanceStatus)
	r.Post("/api/admin/maintenance/login", s.maintenanceLogin)
	r.Get("/api/admin/maintenance/detect-install", func(w http.ResponseWriter, r *http.Request) {
		if e := s.maintenanceDetect(w, r, domain.Actor{}); e != nil {
			writeError(w, e)
		}
	})
	for _, route := range []struct {
		method, path string
		handler      endpoint
	}{{"POST", "/api/admin/maintenance", s.maintenanceSet}, {"GET", "/api/admin/database-backups", s.backupList}, {"GET", "/api/admin/database-backups/{filename}", s.backupDownload}, {"HEAD", "/api/admin/database-backups/{filename}", s.backupDownload}, {"POST", "/api/admin/database-backups/upload", s.backupUpload}, {"DELETE", "/api/admin/database-backups", s.backupDelete}} {
		r.MethodFunc(route.method, route.path, func(w http.ResponseWriter, r *http.Request) {
			if !expressRouteParameters(w, r) {
				return
			}
			if _, e := maintenance.Login(maintenanceCookie(r)); e != nil {
				writeError(w, e)
				return
			}
			if e := route.handler(w, r, domain.Actor{}); e != nil {
				writeError(w, e)
			}
		})
	}
	r.NotFound(s.notFound)
	r.MethodNotAllowed(s.notFound)
	return r
}

// maintenanceCookie 读取 r 的原维护 Cookie，不把普通 Bearer/API Key 当维护身份。
func maintenanceCookie(r *http.Request) string {
	cookie, e := r.Cookie("immich_maintenance_token")
	if e != nil {
		return ""
	}
	return cookie.Value
}

// setMaintenanceCookie 向 w 写原一天、HttpOnly、SameSite=Lax Cookie；Secure 来自 r 的已沿用代理协议判断。
func setMaintenanceCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{Name: "immich_maintenance_token", Value: token, Path: "/", MaxAge: 86400, Expires: time.Now().Add(24 * time.Hour), HttpOnly: true, Secure: futoRequestSecure(r), SameSite: http.SameSiteLaxMode})
}

// maintenanceStatus 向 w 返回 r Cookie 对应的公开/私有状态；正常模式始终保持 active=false/action=end。
func (s *Server) maintenanceStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.maintenance.Status(maintenanceCookie(r)))
}

// maintenanceLogin 校验 r 的 token DTO；正常模式保持原 400，维护模式优先显式 token 再读 Cookie，成功续 Cookie 并返回完整 JWT 载荷。
func (s *Server) maintenanceLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token json.RawMessage `json:"token"`
	}
	if e := decode(r, &body); e != nil {
		writeError(w, e)
		return
	}
	if len(body.Token) > 0 && queueJSONType(body.Token) != "string" {
		writeError(w, queueTypeIssue("string", queueJSONType(body.Token), []string{"token"}))
		return
	}
	if !s.maintenance.Active() {
		writeError(w, &domain.Fault{Kind: domain.Invalid, Message: "Not in maintenance mode"})
		return
	}
	token := maintenanceCookie(r)
	if len(body.Token) > 0 {
		_ = json.Unmarshal(body.Token, &token)
	}
	auth, e := s.maintenance.Login(token)
	if e != nil {
		writeError(w, e)
		return
	}
	setMaintenanceCookie(w, r, token)
	writeJSON(w, 201, auth)
}

// maintenanceDetect 随 r 取消探测已有目录并写原 .immich 标记；actor 已由正常模式管理员或维护路由范围校验。
func (s *Server) maintenanceDetect(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	folders, e := s.maintenance.DetectInstall(r.Context())
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]any{"storage": folders})
	return nil
}

// maintenanceActionBody 从 r 解析原枚举和可选字符串；恢复动作缺少文件名时在任何状态写入前拒绝。
func maintenanceActionBody(r *http.Request) (domain.MaintenanceAction, error) {
	var raw struct {
		Action     json.RawMessage `json:"action"`
		Restore    json.RawMessage `json:"restoreBackupFilename"`
		Repository json.RawMessage `json:"rollbackRepositoryId"`
		Snapshot   json.RawMessage `json:"rollbackSnapshotId"`
	}
	var body domain.MaintenanceAction
	if e := decode(r, &raw); e != nil {
		return body, e
	}
	actions := []string{"start", "end", "select_database_restore", "restore_database", "rollback"}
	_ = json.Unmarshal(raw.Action, &body.Action)
	valid := false
	for _, value := range actions {
		if body.Action == value {
			valid = true
		}
	}
	issues := []domain.ValidationIssue{}
	if !valid {
		quoted := make([]string, len(actions))
		for i, value := range actions {
			quoted[i] = `"` + value + `"`
		}
		issues = append(issues, domain.ValidationIssue{Code: "invalid_value", Values: actions, Path: []string{"action"}, Message: "Invalid option: expected one of " + strings.Join(quoted, "|")})
	}
	for _, field := range []struct {
		name   string
		value  json.RawMessage
		target **string
	}{{"restoreBackupFilename", raw.Restore, &body.RestoreBackupFilename}, {"rollbackRepositoryId", raw.Repository, &body.RollbackRepositoryID}, {"rollbackSnapshotId", raw.Snapshot, &body.RollbackSnapshotID}} {
		if len(field.value) == 0 {
			continue
		}
		if queueJSONType(field.value) != "string" {
			issues = append(issues, domain.ValidationIssue{Expected: "string", Code: "invalid_type", Path: []string{field.name}, Message: "Invalid input: expected string, received " + queueJSONType(field.value)})
			continue
		}
		var value string
		_ = json.Unmarshal(field.value, &value)
		*field.target = &value
	}
	if len(issues) > 0 {
		return body, &domain.ValidationFault{Issues: issues}
	}
	if body.Action == "restore_database" && (body.RestoreBackupFilename == nil || *body.RestoreBackupFilename == "") {
		return body, &domain.ValidationFault{Issues: []domain.ValidationIssue{{Code: "custom", Path: []string{"restoreBackupFilename"}, Message: "Backup filename is required when action is restore_database"}}}
	}
	return body, nil
}

// maintenanceSet 根据 actor/r 的原 DTO 执行进入/选择/结束或受理真实数据库恢复；尚未迁移的 FUTO 回滚明确 501。
func (s *Server) maintenanceSet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	action, e := maintenanceActionBody(r)
	if e != nil {
		return e
	}
	var token string
	if s.maintenance.Active() {
		e = s.maintenance.SetAction(r.Context(), action)
	} else {
		token, e = s.maintenance.Start(r.Context(), action, actor.User.Name)
	}
	if errors.Is(e, application.ErrMaintenanceActionUnavailable) {
		writeJSON(w, 501, map[string]string{"message": "Maintenance FUTO rollback execution is not implemented"})
		return nil
	}
	if e != nil {
		return e
	}
	if token != "" {
		setMaintenanceCookie(w, r, token)
	}
	w.WriteHeader(201)
	return nil
}

// maintenanceRestoreSetup 只允许 r 所在空实例进入原选择恢复状态，成功向 w 提供真实维护 Cookie。
func (s *Server) maintenanceRestoreSetup(w http.ResponseWriter, r *http.Request) {
	token, e := s.maintenance.StartRestore(r.Context())
	if e != nil {
		writeError(w, e)
		return
	}
	setMaintenanceCookie(w, r, token)
	w.WriteHeader(201)
}
