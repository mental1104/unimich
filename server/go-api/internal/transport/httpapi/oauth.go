package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// oauthRoutes 注册原六个入口，link/unlink 保留默认 all 权限，不能用 user.read 范围密钥执行关联。
func (s *Server) oauthRoutes(r chi.Router) {
	r.Get("/api/oauth/mobile-redirect", s.oauthMobileRedirect)
	r.Post("/api/oauth/authorize", s.oauthAuthorize)
	r.Post("/api/oauth/callback", s.oauthCallback)
	r.Post("/api/oauth/backchannel-logout", s.oauthBackchannel)
	s.route(r, "POST", "/api/oauth/link", "all", false, s.oauthLink)
	s.route(r, "POST", "/api/oauth/unlink", "all", false, s.oauthUnlink)
}

// oauthBody 严格校验 fields 的字符串字段及 required，非对象保留原 Zod 明细；其他字段按原忽略。
func oauthBody(r *http.Request, fields, required []string) (map[string]*string, error) {
	var raw json.RawMessage
	if e := decode(r, &raw); e != nil {
		return nil, e
	}
	if queueJSONType(raw) != "object" {
		return nil, hlsValidation([]domain.ValidationIssue{operationTypeIssue("object", raw, []any{})})
	}
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	result := map[string]*string{}
	issues := []domain.ValidationIssue{}
	for _, name := range fields {
		value, exists := object[name]
		mandatory := false
		for _, key := range required {
			if key == name {
				mandatory = true
			}
		}
		if !exists && !mandatory {
			continue
		}
		if queueJSONType(value) != "string" {
			issues = append(issues, operationTypeIssue("string", value, []any{name}))
			continue
		}
		var text string
		_ = json.Unmarshal(value, &text)
		if name == "url" && text == "" {
			minimum, yes := float64(1), true
			issues = append(issues, domain.ValidationIssue{Origin: "string", Code: "too_small", Minimum: &minimum, Inclusive: &yes, JSONPath: []any{name}, Message: "Too small: expected string to have >=1 characters"})
		}
		result[name] = &text
	}
	return result, hlsValidation(issues)
}

// oauthCookieValue 读取原 Cookie 并按 cookie-parser 的 URI 解码；显式 DTO 空值仍由调用者保留而不回退。
func oauthCookieValue(r *http.Request, name string) string {
	cookie, e := r.Cookie(name)
	if e != nil {
		return ""
	}
	value, e := url.PathUnescape(cookie.Value)
	if e != nil {
		return cookie.Value
	}
	return value
}

// setOAuthCookie 采用原 400 天、Lax、路径和认证可见性；对提供方状态编码，避免头值中的分隔符破坏 Cookie。
func setOAuthCookie(w http.ResponseWriter, r *http.Request, name, value string, httpOnly bool) {
	encoded := strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
	http.SetCookie(w, &http.Cookie{Name: name, Value: encoded, Path: "/", HttpOnly: httpOnly, Secure: futoRequestSecure(r), SameSite: http.SameSiteLaxMode, MaxAge: 400 * 24 * 3600, Expires: time.Now().Add(400 * 24 * time.Hour)})
}

// oauthMobileRedirect 保留原 app.immich 安装协议和 split('?',2) 行为，不根据产品品牌更改已有回调身份。
func (s *Server) oauthMobileRedirect(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.RequestURI, "?")
	query := ""
	if len(parts) > 1 {
		query = parts[1]
	}
	writeMobileRedirect(w, r, "app.immich:///oauth-callback?"+query)
}

// oauthAuthorize 校验 r 的原 DTO 并设置实际 state/verifier Cookie；外部显式持有状态时不覆盖已有 Cookie。
func (s *Server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	body, e := oauthBody(r, []string{"redirectUri", "state", "codeChallenge"}, []string{"redirectUri"})
	if e != nil {
		writeError(w, e)
		return
	}
	result, e := s.oauth.Authorize(r.Context(), domain.OAuthAuthorizeInput{RedirectURI: *body["redirectUri"], State: body["state"], CodeChallenge: body["codeChallenge"]})
	if e != nil {
		writeError(w, e)
		return
	}
	if body["state"] == nil || *body["state"] == "" {
		setOAuthCookie(w, r, "immich_oauth_state", result.State, true)
	}
	if result.CodeVerifier != nil {
		setOAuthCookie(w, r, "immich_oauth_code_verifier", *result.CodeVerifier, true)
	}
	writeJSON(w, 201, map[string]string{"url": result.URL})
}

// oauthCallbackInput 解析原 URL/state/verifier，只有未提供的字段才从 Cookie 回退，保留显式空值的失败边界。
func oauthCallbackInput(r *http.Request) (domain.OAuthCallbackInput, error) {
	body, e := oauthBody(r, []string{"url", "state", "codeVerifier"}, []string{"url"})
	if e != nil {
		return domain.OAuthCallbackInput{}, e
	}
	state, verifier := oauthCookieValue(r, "immich_oauth_state"), oauthCookieValue(r, "immich_oauth_code_verifier")
	if body["state"] != nil {
		state = *body["state"]
	}
	if body["codeVerifier"] != nil {
		verifier = *body["codeVerifier"]
	}
	return domain.OAuthCallbackInput{URL: *body["url"], State: state, CodeVerifier: verifier}, nil
}

// writeIdentityLogin 向 w 返回原登录 DTO；凭据仅交付当前发起方，账号密码和提供方 ID token 不进入响应。
func writeIdentityLogin(w http.ResponseWriter, result application.LoginResult) {
	user := result.User
	writeJSON(w, 201, struct {
		AccessToken          string `json:"accessToken"`
		UserID               string `json:"userId"`
		UserEmail            string `json:"userEmail"`
		Name                 string `json:"name"`
		ProfileImagePath     string `json:"profileImagePath"`
		IsAdmin              bool   `json:"isAdmin"`
		ShouldChangePassword bool   `json:"shouldChangePassword"`
		IsOnboarded          bool   `json:"isOnboarded"`
	}{result.Token, user.ID, user.Email, user.Name, user.ProfileImagePath, user.IsAdmin, user.ShouldChangePassword, result.Onboarded})
}

// oauthCallback 执行真实回调后清除临时 Cookie，并设置原 OAuth 三个认证 Cookie；失败不创建伪会话。
func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	input, e := oauthCallbackInput(r)
	if e != nil {
		writeError(w, e)
		return
	}
	var appVersion *string
	if value := r.Header.Get("x-immich-client-version"); value != "" {
		appVersion = &value
	}
	result, e := s.oauth.Callback(r.Context(), input, r.Header.Get("devicetype"), r.Header.Get("devicemodel"), appVersion)
	if e != nil {
		writeError(w, e)
		return
	}
	for _, name := range []string{"immich_oauth_state", "immich_oauth_code_verifier"} {
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", Expires: time.Unix(0, 0), MaxAge: -1})
	}
	setOAuthCookie(w, r, "immich_access_token", result.Token, true)
	setOAuthCookie(w, r, "immich_auth_type", "oauth", true)
	setOAuthCookie(w, r, "immich_is_authenticated", "true", false)
	writeIdentityLogin(w, result)
}

// oauthLink 验证 r 的回调并为 actor 本人建立关联，返回完整原管理资料；不能代替 callback 登录。
func (s *Server) oauthLink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	input, e := oauthCallbackInput(r)
	if e != nil {
		return e
	}
	user, e := s.oauth.Link(r.Context(), actor, input)
	if e != nil {
		return e
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// oauthUnlink 清空 actor 账号与当前会话的提供方关联，返回真实资料，不撤销既有登录。
func (s *Server) oauthUnlink(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	user, e := s.oauth.Unlink(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// oauthBackchannel 支持原 form 或 JSON DTO；只在真实签名验证和会话删除完成后返回原空 200。
func (s *Server) oauthBackchannel(w http.ResponseWriter, r *http.Request) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var raw string
	var e error
	if kind == "application/x-www-form-urlencoded" {
		// 全局解析后的PostForm只含正文，不能再次合并URL查询并让坏查询改变原Body DTO。
		if _, parsed := r.Context().Value(parsedBodyJSONKey{}).([]byte); !parsed {
			e = r.ParseForm()
		}
		if e == nil {
			values, exists := r.PostForm["logout_token"]
			if !exists {
				e = hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", nil, []any{"logout_token"})})
			} else if len(values) != 1 {
				e = hlsValidation([]domain.ValidationIssue{operationTypeIssue("string", json.RawMessage(`[]`), []any{"logout_token"})})
			} else {
				raw = values[0]
			}
		}
	} else {
		var body map[string]*string
		body, e = oauthBody(r, []string{"logout_token"}, []string{"logout_token"})
		if e == nil {
			raw = *body["logout_token"]
		}
	}
	if e == nil {
		e = s.oauth.Backchannel(r.Context(), raw)
	}
	if e != nil {
		writeError(w, e)
		return
	}
	w.WriteHeader(200)
}
