package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"time"
)

// futoAuthRoutes 保留 Immich 外层管理员/all 门禁；SDK PublicRoute 不会绕过该层。
func (s *Server) futoAuthRoutes(r chi.Router) {
	s.route(r, "POST", "/api/futo-backups/auth/oidc/device/authorize", "all", true, s.futoConnectAuthorize)
	s.route(r, "POST", "/api/futo-backups/auth/oidc/device/token", "all", true, s.futoConnectToken)
	s.route(r, "POST", "/api/futo-backups/auth/session/device/authorize", "all", true, s.futoSessionAuthorize)
	s.route(r, "POST", "/api/futo-backups/auth/session/device/token", "all", true, s.futoSessionToken)
	s.route(r, "POST", "/api/futo-backups/auth/session", "all", true, s.futoCreateSession)
	s.route(r, "POST", "/api/futo-backups/auth/ticket", "all", true, s.futoCreateTicket)
}

// futoAuthError 向 w 写原特殊状态/原因，未知内部错误交给既有 FUTO 方法名封套，绝不回显凭据。
func futoAuthError(w http.ResponseWriter, e error, message string) error {
	var failure *domain.FutoAuthFailure
	if errors.As(e, &failure) {
		writeJSON(w, failure.Status, struct {
			Message string `json:"message"`
			Reason  string `json:"reason,omitempty"`
		}{failure.Message, failure.Reason})
		return nil
	}
	return futoIntegrationError(e, message)
}

// futoConnectAuthorize 在管理员授权后启动实际提供方 connect 登录，原 POST 成功 201。
func (s *Server) futoConnectAuthorize(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	raw, e := s.futoAuth.Authorize(r.Context(), false)
	if e != nil {
		return futoAuthError(w, e, "Failed to connect device authorize")
	}
	futoSDKResponse(w, 201, raw)
	return nil
}

// futoSessionAuthorize 在已连接账号上启动 identity 登录，不额外生成或旋转安装密钥。
func (s *Server) futoSessionAuthorize(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	raw, e := s.futoAuth.Authorize(r.Context(), true)
	if e != nil {
		return futoAuthError(w, e, "Failed to session device authorize")
	}
	futoSDKResponse(w, 201, raw)
	return nil
}

// futoDeviceCode 验证 r 的必需非空 deviceCode，未知客户端 connection 字段按原 DTO 丢弃。
func futoDeviceCode(r *http.Request) (string, error) {
	body, e := passkeyObject(r)
	if e != nil {
		return "", e
	}
	raw := body["deviceCode"]
	if queueJSONType(raw) != "string" {
		issues := []domain.ValidationIssue{operationTypeIssue("string", raw, []any{"deviceCode"})}
		// 冻结 Zod 的 min(1) 仍会对错误类型的空数组追加长度问题，不能只保留类型错误。
		if queueJSONType(raw) == "array" {
			var items []json.RawMessage
			_ = json.Unmarshal(raw, &items)
			if len(items) == 0 {
				one, yes := float64(1), true
				issues = append(issues, domain.ValidationIssue{Code: "too_small", Origin: "array", Minimum: &one, Inclusive: &yes, Path: []string{"deviceCode"}, Message: "Too small: expected array to have >=1 items"})
			}
		}
		return "", hlsValidation(issues)
	}
	var code string
	_ = json.Unmarshal(raw, &code)
	if code == "" {
		one, yes := float64(1), true
		return "", hlsValidation([]domain.ValidationIssue{{Code: "too_small", Origin: "string", Minimum: &one, Inclusive: &yes, Path: []string{"deviceCode"}, Message: "Too small: expected string to have >=1 characters"}})
	}
	return code, nil
}

// futoConnectToken 轮询并持久化真实云连接，HTTP 200 中仍可能是原 FAILURE 状态。
func (s *Server) futoConnectToken(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	code, e := futoDeviceCode(r)
	if e != nil {
		return e
	}
	writeJSON(w, 200, s.futoAuth.Poll(r.Context(), code, false))
	return nil
}

// futoSessionToken 只接受已绑定云账号的身份，不用登录另一个账号替换现有云后端。
func (s *Server) futoSessionToken(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	code, e := futoDeviceCode(r)
	if e != nil {
		return e
	}
	writeJSON(w, 200, s.futoAuth.Poll(r.Context(), code, true))
	return nil
}

// futoCreateSession 验证 r.token 后设置原 sdk-session cookie，令牌只进浏览器 Cookie，不进日志或 JSON 正文。
func (s *Server) futoCreateSession(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	raw := body["token"]
	if queueJSONType(raw) != "string" {
		return hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", raw, []any{"token"})})
	}
	var token string
	_ = json.Unmarshal(raw, &token)
	if e = s.futoAuth.Authenticate(r.Context(), token); e != nil {
		return futoAuthError(w, e, "Failed to create session")
	}
	secure := futoRequestSecure(r)
	cookie := &http.Cookie{Name: "sdk-session", Value: token, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: 2592000, Expires: time.Now().Add(30 * 24 * time.Hour)}
	http.SetCookie(w, cookie)
	w.WriteHeader(201)
	return nil
}

// futoCreateTicket 验证原 action 和通用 UUID，本地 repositoryId 在用例中转换成真实 remoteId。
func (s *Server) futoCreateTicket(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := passkeyObject(r)
	if e != nil {
		return e
	}
	issues := []domain.ValidationIssue{}
	var input domain.FutoTicketInput
	_ = json.Unmarshal(body["action"], &input.Action)
	if !oneOf(input.Action, "repository.delete", "repository.disable-worm") {
		issues = append(issues, operationEnumIssue([]string{"repository.delete", "repository.disable-worm"}, []any{"action"}))
	}
	raw := body["repositoryId"]
	if queueJSONType(raw) != "string" {
		issues = append(issues, operationTypeIssue("string", raw, []any{"repositoryId"}))
	} else {
		_ = json.Unmarshal(raw, &input.RepositoryID)
		if !presetUUIDPattern.MatchString(input.RepositoryID) {
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "invalid_format", Format: "uuid", Pattern: "/" + presetUUIDPattern.String() + "/", Path: []string{"repositoryId"}, Message: "Invalid UUID"})
		}
	}
	if e = hlsValidation(issues); e != nil {
		return e
	}
	result, e := s.futoAuth.Ticket(r.Context(), input)
	if e != nil {
		return futoAuthError(w, e, "Failed to create ticket")
	}
	futoSDKResponse(w, 201, result)
	return nil
}

// futoSDKResponse 保留原 Nest 对不受响应 schema 校验的 SDK 返回值：null 无正文，对象/数组为 JSON，标量为 HTML 文本。
func futoSDKResponse(w http.ResponseWriter, status int, raw json.RawMessage) {
	var value any
	if json.Unmarshal(raw, &value) != nil || value == nil {
		w.WriteHeader(status)
		return
	}
	switch scalar := value.(type) {
	case string:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(scalar))
	case float64:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		encoded, _ := json.Marshal(scalar)
		if scalar == 0 {
			encoded = []byte("0")
		}
		_, _ = w.Write(encoded)
	case bool:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		if scalar {
			_, _ = w.Write([]byte("true"))
		} else {
			_, _ = w.Write([]byte("false"))
		}
	default:
		writeJSON(w, status, raw)
	}
}
