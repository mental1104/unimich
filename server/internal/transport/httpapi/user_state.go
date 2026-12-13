package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// userRoutes 为 r 注册已实现的会话、用户状态和偏好入口，所有业务请求仍经应用层权限检查。
func (s *Server) userRoutes(r chi.Router) {
	s.route(r, "GET", "/api/fork/browse-preferences/{scope}", "userPreference.read", false, s.browseSnapshot)
	s.route(r, "PATCH", "/api/fork/browse-preferences/{scope}", "userPreference.update", false, s.browseSnapshot)
	// 个人偏好和引导沿用上游独立scope；user.read/update不能代替这些API Key权限。
	s.route(r, "GET", "/api/users/me/preferences", "userPreference.read", false, s.preferences)
	s.route(r, "PUT", "/api/users/me/preferences", "userPreference.update", false, s.updatePreferences)
	s.route(r, "PATCH", "/api/users/me/preferences", "userPreference.update", false, s.updatePreferences)
	s.route(r, "GET", "/api/users/me/onboarding", "userOnboarding.read", false, s.onboarding)
	s.route(r, "PUT", "/api/users/me/onboarding", "userOnboarding.update", false, s.setOnboarding)
	s.route(r, "DELETE", "/api/users/me/onboarding", "userOnboarding.delete", false, s.clearOnboarding)
	s.route(r, "GET", "/api/users/me/calendar-heatmap", "user.read", false, s.calendar)
	s.route(r, "PUT", "/api/admin/users/{id}", "adminUser.update", true, s.updateAdminUser)
	s.route(r, "PATCH", "/api/admin/users/{id}", "adminUser.update", true, s.updateAdminUser)
	s.route(r, "DELETE", "/api/admin/users/{id}", "adminUser.delete", true, s.trashUser)
	s.route(r, "POST", "/api/admin/users/{id}/restore", "adminUser.delete", true, s.restoreUser)
	s.route(r, "GET", "/api/admin/users/{id}/preferences", "adminUser.read", true, s.preferences)
	s.route(r, "PUT", "/api/admin/users/{id}/preferences", "adminUser.update", true, s.updatePreferences)
	s.route(r, "PATCH", "/api/admin/users/{id}/preferences", "adminUser.update", true, s.updatePreferences)
	s.route(r, "GET", "/api/admin/users/{id}/sessions", "adminSession.read", true, s.sessions)
	s.route(r, "GET", "/api/admin/users/{id}/statistics", "adminUser.read", true, s.statistics)
	s.route(r, "GET", "/api/admin/users/{id}/calendar-heatmap", "adminUser.read", true, s.calendar)
	s.route(r, "GET", "/api/sessions", "session.read", false, s.sessions)
	s.route(r, "POST", "/api/sessions", "session.create", false, s.createSession)
	s.route(r, "PUT", "/api/sessions/{id}", "session.update", false, s.updateSession)
	s.route(r, "PATCH", "/api/sessions/{id}", "session.update", false, s.updateSession)
	s.route(r, "DELETE", "/api/sessions", "session.delete", false, s.deleteSessions)
	s.route(r, "DELETE", "/api/sessions/{id}", "session.delete", false, s.deleteSessions)
	s.route(r, "POST", "/api/sessions/{id}/lock", "session.lock", false, s.lockSession)
	s.route(r, "POST", "/api/auth/pin-code", "pinCode.create", false, s.pin)
	s.route(r, "PUT", "/api/auth/pin-code", "pinCode.update", false, s.pin)
	s.route(r, "DELETE", "/api/auth/pin-code", "pinCode.delete", false, s.pin)
	s.route(r, "POST", "/api/auth/session/unlock", "all", false, s.unlockSession)
	s.route(r, "POST", "/api/auth/session/lock", "all", false, s.lockSession)
}

// userTarget 从 r 的管理路径提取目标 id，普通路径始终使用 actor 自己，返回 id/是否管理入口或校验错误。
func userTarget(r *http.Request, actor domain.Actor) (string, bool, error) {
	id := chi.URLParam(r, "id")
	if id == "" {
		return actor.User.ID, false, nil
	}
	if !validID(id) {
		return "", false, invalidBody()
	}
	return id, true, nil
}

// preferences 返回 actor 对 r 目标用户可读取的真实偏好，w 为响应输出。
func (s *Server) preferences(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, admin, e := userTarget(r, actor)
	if e != nil {
		return e
	}
	value, e := s.identity.Preferences(r.Context(), actor, id, admin)
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// updatePreferences 校验 r 的部分修改并持久化到 actor 被授权的用户，返回合并后的完整偏好。
func (s *Server) updatePreferences(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, admin, e := userTarget(r, actor)
	if e != nil {
		return e
	}
	var patch domain.PreferencesPatch
	if e = decode(r, &patch); e != nil {
		return e
	}
	value, e := s.identity.UpdatePreferences(r.Context(), actor, id, admin, patch)
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// onboarding 返回 actor 本人的引导状态，w/r 为当前请求交换。
func (s *Server) onboarding(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	value, e := s.identity.Onboarding(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Value bool `json:"isOnboarded"`
	}{value})
	return nil
}

// setOnboarding 保存 r 中必须明确给出的布尔状态，不能用缺失字段隐式重置 actor 的状态。
func (s *Server) setOnboarding(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Value *bool `json:"isOnboarded" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Value == nil {
		return invalidBody()
	}
	if e := s.identity.SetOnboarding(r.Context(), actor, body.Value); e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Value bool `json:"isOnboarded"`
	}{*body.Value})
	return nil
}

// clearOnboarding 删除 actor 本人的引导 metadata，w/r 为当前请求交换。
func (s *Server) clearOnboarding(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := s.identity.SetOnboarding(r.Context(), actor, nil); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// calendar 解析 r 的 UTC 日期范围并返回 actor 被授权用户的连续统计，空日来自实际查询后的补零。
func (s *Server) calendar(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, admin, e := userTarget(r, actor)
	if e != nil {
		return e
	}
	to := time.Now().UTC()
	to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	if value := r.URL.Query().Get("to"); value != "" {
		to, e = time.Parse("2006-01-02", value)
		if e != nil {
			return invalidBody()
		}
	}
	from := to.AddDate(0, 0, -363)
	if value := r.URL.Query().Get("from"); value != "" {
		from, e = time.Parse("2006-01-02", value)
		if e != nil {
			return invalidBody()
		}
	}
	kind := r.URL.Query().Get("type")
	if kind != "" && kind != "Upload" && kind != "Taken" {
		return invalidBody()
	}
	value, e := s.identity.Calendar(r.Context(), actor, id, admin, from, to, kind == "Taken")
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// queryBool 读取 r 中 key 的可选布尔过滤，只接受原协议的 true/false，返回 nil 表示未指定。
func queryBool(r *http.Request, key string) (*bool, error) {
	value, exists := r.URL.Query()[key]
	if !exists {
		return nil, nil
	}
	if len(value) != 1 || (value[0] != "true" && value[0] != "false") {
		return nil, invalidBody()
	}
	parsed, _ := strconv.ParseBool(value[0])
	return &parsed, nil
}

// statistics 按 r 指定的过滤查询真实资源统计，actor 已由管理路由授权。
func (s *Server) statistics(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, _, e := userTarget(r, actor)
	if e != nil {
		return e
	}
	favorite, e := queryBool(r, "isFavorite")
	if e != nil {
		return e
	}
	trashed, e := queryBool(r, "isTrashed")
	if e != nil {
		return e
	}
	var visibility *string
	if value := r.URL.Query().Get("visibility"); value != "" {
		if value != "timeline" && value != "archive" && value != "hidden" && value != "locked" {
			return invalidBody()
		}
		visibility = &value
	}
	q := domain.AssetStatisticsQuery{Visibility: visibility, Favorite: favorite}
	if trashed != nil {
		q.Trashed = *trashed
	}
	value, e := s.identity.UserStatistics(r.Context(), actor, id, q)
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// sessionResponse 是不含摘要的会话 DTO，ExpiresAt 缺失时省略，AppVersion 的 nil 保留为 null。
type sessionResponse struct {
	ID         string  `json:"id"`
	CreatedAt  string  `json:"createdAt"`
	UpdatedAt  string  `json:"updatedAt"`
	ExpiresAt  *string `json:"expiresAt,omitempty"`
	Current    bool    `json:"current"`
	DeviceType string  `json:"deviceType"`
	DeviceOS   string  `json:"deviceOS"`
	AppVersion *string `json:"appVersion"`
	Pending    bool    `json:"isPendingSyncReset"`
}

// sessionDTO 将 value 转为协议 DTO；currentID 只由读取本人列表时传入，其他响应保持 current=false。
func sessionDTO(value domain.Session, currentID string) sessionResponse {
	result := sessionResponse{ID: value.ID, CreatedAt: dateTime(value.CreatedAt), UpdatedAt: dateTime(value.UpdatedAt), Current: value.ID == currentID, DeviceType: value.DeviceType, DeviceOS: value.DeviceOS, AppVersion: value.AppVersion, Pending: value.PendingSyncReset}
	if value.ExpiresAt != nil {
		v := dateTime(*value.ExpiresAt)
		result.ExpiresAt = &v
	}
	return result
}

// sessions 读取 actor 有权查看的 r 目标用户会话，只有本人列表标记当前会话。
func (s *Server) sessions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, admin, e := userTarget(r, actor)
	if e != nil {
		return e
	}
	sessions, e := s.identity.Sessions(r.Context(), actor, id, admin)
	if e != nil {
		return e
	}
	current := ""
	if !admin && actor.Session != nil {
		current = actor.Session.ID
	}
	result := make([]sessionResponse, 0, len(sessions))
	for _, value := range sessions {
		result = append(result, sessionDTO(value, current))
	}
	writeJSON(w, 200, result)
	return nil
}

// createSession 根据 r 创建 actor 的子会话，只在创建响应中返回一次原始 token。
func (s *Server) createSession(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Duration   *int64 `json:"duration"`
		DeviceType string `json:"deviceType"`
		DeviceOS   string `json:"deviceOS"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	session, token, e := s.identity.CreateSession(r.Context(), actor, body.Duration, body.DeviceOS, body.DeviceType)
	if e != nil {
		return e
	}
	writeJSON(w, 201, struct {
		sessionResponse
		Token string `json:"token"`
	}{sessionDTO(session, ""), token})
	return nil
}

// updateSession 根据 r 更新 actor 拥有的会话同步标志，越权或空更新按协议拒绝。
func (s *Server) updateSession(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	pending, e := sessionPendingInput(r)
	if e != nil {
		return e
	}
	value, e := s.identity.UpdateSession(r.Context(), actor, id, pending)
	if e != nil {
		return e
	}
	writeJSON(w, 200, sessionDTO(value, ""))
	return nil
}

// deleteSessions 根据 r 撤销指定会话或除当前会话之外的全部登录，目标始终限定 actor 账号。
func (s *Server) deleteSessions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if id != "" && !validID(id) {
		return invalidBody()
	}
	if e := s.identity.DeleteSessions(r.Context(), actor, id); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// pinBody 保留 PIN 操作的旧凭据和新 PIN 字段，密码不写日志或响应。
type pinBody struct {
	PIN      *string `json:"pinCode"`
	Password *string `json:"password"`
	Next     *string `json:"newPinCode"`
}

// validPIN 验证 value 为六位 ASCII 数字，不按文档旧描述放宽成四位 PIN。
func validPIN(value string) bool {
	if len(value) != 6 {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// pin 根据 r 方法执行 actor 的 PIN 设置/修改/重置，先校验明确给出的 PIN 格式。
func (s *Server) pin(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	action := "delete"
	if r.Method == "POST" {
		action = "create"
	}
	if r.Method == "PUT" {
		action = "update"
	}
	body, err := pinInput(r, action)
	if err != nil {
		return err
	}
	next := ""
	if action == "create" {
		next = *body.PIN
	} else if action == "update" {
		next = *body.Next
	}
	if e := s.identity.PIN(r.Context(), actor, action, body.Password, body.PIN, next); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// unlockSession 根据 r 的 PIN 解锁 actor 当前会话，不允许 API Key 冒充会话。
func (s *Server) unlockSession(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, err := pinInput(r, "unlock")
	if err != nil {
		return err
	}
	if e := s.identity.UnlockSession(r.Context(), actor, body.PIN); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// lockSession 锁定 r 指定或 actor 当前的会话，w 为无正文响应。
func (s *Server) lockSession(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if id != "" && !validID(id) {
		return invalidBody()
	}
	if e := s.identity.LockSession(r.Context(), actor, id); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// nullableString 从 raw 解析可显式为 null 的字符串，返回值、字段是否出现以及格式错误。
func nullableString(raw json.RawMessage) (*string, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	var value *string
	if e := json.Unmarshal(raw, &value); e != nil {
		return nil, true, invalidBody()
	}
	return value, true, nil
}

// storageLabel 清除文件名非法字符和结尾空格/点；保留空结果交给应用层转换为 null。
func storageLabel(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || (r >= 127 && r <= 159) || strings.ContainsRune(`/\?<>:*|"`, r) {
			return -1
		}
		return r
	}, value)
	value = strings.TrimRight(value, ". ")
	if value == "." || value == ".." {
		return ""
	}
	upper := strings.ToUpper(strings.SplitN(value, ".", 2)[0])
	if upper == "CON" || upper == "PRN" || upper == "AUX" || upper == "NUL" || (len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) && upper[3] >= '0' && upper[3] <= '9') {
		return ""
	}
	for len(value) > 255 {
		_, size := utf8.DecodeLastRuneInString(value)
		value = value[:len(value)-size]
	}
	return value
}

// updateAdminUser 解码 r 的完整管理资料修改，保留 nullable 字段是否出现，交由应用层验证 actor 权限。
func (s *Server) updateAdminUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	var body struct {
		Name                 *string         `json:"name"`
		Email                *string         `json:"email"`
		Password             *string         `json:"password"`
		ShouldChangePassword *bool           `json:"shouldChangePassword"`
		Admin                *bool           `json:"isAdmin"`
		PIN                  json.RawMessage `json:"pinCode"`
		Storage              json.RawMessage `json:"storageLabel"`
		Quota                json.RawMessage `json:"quotaSizeInBytes"`
		Avatar               json.RawMessage `json:"avatarColor"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Email != nil {
		value, ok := normalizedEmail(body.Email)
		if !ok {
			return invalidBody()
		}
		body.Email = &value
	}
	pin, setPIN, e := nullableString(body.PIN)
	if e != nil {
		return e
	}
	if pin != nil && !validPIN(*pin) {
		return invalidBody()
	}
	label, setLabel, e := nullableString(body.Storage)
	if e != nil {
		return e
	}
	if label != nil {
		value := storageLabel(*label)
		label = &value
		if value == "" {
			label = nil
		}
	}
	color, setColor, e := nullableString(body.Avatar)
	if e != nil {
		return e
	}
	if color != nil && !validAvatarColor(*color) {
		return invalidBody()
	}
	var quota *int64
	if len(body.Quota) > 0 {
		if e = json.Unmarshal(body.Quota, &quota); e != nil {
			return invalidBody()
		}
	}
	change := application.AdminUserChange{ProfileChange: application.ProfileChange{Name: body.Name, Email: body.Email, Password: body.Password, AvatarColor: color, SetAvatarColor: setColor}, PIN: pin, SetPIN: setPIN, StorageLabel: label, SetStorageLabel: setLabel, QuotaSize: quota, SetQuota: len(body.Quota) > 0, Admin: body.Admin, ShouldChangePassword: body.ShouldChangePassword}
	user, e := s.identity.UpdateAdminUser(r.Context(), actor, id, change)
	if e != nil {
		return e
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// validAvatarColor 检查 color 是否为既有头像颜色枚举。
func validAvatarColor(color string) bool {
	for _, known := range []string{"primary", "pink", "red", "yellow", "blue", "green", "purple", "orange", "gray", "amber"} {
		if color == known {
			return true
		}
	}
	return false
}

// trashUser 根据 r 删除 actor 被授权的临时用户；force 只代表投递后台删除，响应仍是 removing 快照。
func (s *Server) trashUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	var body struct {
		Force bool `json:"force"`
	}
	if r.ContentLength != 0 {
		if e := decode(r, &body); e != nil {
			return e
		}
	}
	user, e := s.identity.TrashUser(r.Context(), actor, id, body.Force)
	if e != nil {
		return e
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// restoreUser 恢复 r 指定用户及其相册，actor 必须已通过管理员删除权限检查。
func (s *Server) restoreUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	user, e := s.identity.RestoreUser(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}
