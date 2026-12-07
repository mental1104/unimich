package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"log/slog"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// OAuth 编排原提供方验证、账号关联、声明/头像同步和真实会话；头像失败不阻断登录。
type OAuth struct {
	store    ports.OAuthStore
	users    ports.IdentityStore
	provider ports.OAuthProvider
	config   *ServerInfo
	events   ports.ClientEvents
	images   *UserImages
}

// NewOAuth 注入既有持久化、实时事件、OIDC及images头像管线，config每次读取当前原管理配置，不缓存账号资料。
func NewOAuth(store ports.OAuthStore, users ports.IdentityStore, provider ports.OAuthProvider, config *ServerInfo, events ports.ClientEvents, images *UserImages) *OAuth {
	return &OAuth{store: store, users: users, provider: provider, config: config, events: events, images: images}
}

// configuration 将 ctx 下当前 OAuth 配置转换为类型边界，不把管理密钥传到 HTTP DTO。
func (s *OAuth) configuration(ctx context.Context) (domain.OAuthConfig, error) {
	all, e := s.config.Configuration(ctx, "admin", false)
	if e != nil {
		return domain.OAuthConfig{}, e
	}
	raw, e := json.Marshal(all["oauth"])
	if e != nil {
		return domain.OAuthConfig{}, e
	}
	var config domain.OAuthConfig
	e = json.Unmarshal(raw, &config)
	return config, e
}

// mobileRedirectPattern 保留原移动回调协议，产品改名不改变已安装客户端关联。
var mobileRedirectPattern = regexp.MustCompile(`app\.immich:/+oauth-callback`)

// oauthRedirect 只替换 c 允许的第一个原移动回调标记，保留 URL 的剩余查询参数。
func oauthRedirect(c domain.OAuthConfig, value string) string {
	if c.MobileOverrideEnabled && c.MobileRedirectURI != "" {
		if at := mobileRedirectPattern.FindStringIndex(value); at != nil {
			return value[:at[0]] + c.MobileRedirectURI + value[at[1]:]
		}
	}
	return value
}

// Authorize 在 ctx 下读取开关并发起真实授权发现；未启用时在任何提供方请求之前返回原 400。
func (s *OAuth) Authorize(ctx context.Context, input domain.OAuthAuthorizeInput) (domain.OAuthAuthorization, error) {
	c, e := s.configuration(ctx)
	if e != nil {
		return domain.OAuthAuthorization{}, e
	}
	if !c.Enabled {
		return domain.OAuthAuthorization{}, fault(domain.Invalid, "OAuth is not enabled")
	}
	input.RedirectURI = oauthRedirect(c, input.RedirectURI)
	return s.provider.Authorize(ctx, c, input)
}

// oauthProfile 保留声明缺失与显式 null 的区别；字段仅来自已验证的提供方 JSON，不直接序列化给客户端。
type oauthProfile struct {
	subject, email, name, given, family, preferred, picture string
	label                                                   *string
	labelPresent                                            bool
	quota                                                   *int64
	quotaPresent                                            bool
	admin                                                   bool
	rolePresent                                             bool
}

// oauthString 对 optional/catch 字段采用原严格字符串与 trim；非字符串等同未提供。
func oauthString(claims map[string]json.RawMessage, name string, trim bool) string {
	var value string
	if json.Unmarshal(claims[name], &value) != nil {
		return ""
	}
	if trim {
		return strings.TrimSpace(value)
	}
	return value
}

// oauthLabel 保留原 sanitize-filename 删除字符、设备名、末尾点空格与 255 字节限制；空结果仍为空，不生成占位目录。
func oauthLabel(value string) string {
	var out strings.Builder
	for _, r := range value {
		if r < 32 || r >= 128 && r <= 159 || strings.ContainsRune("/\\?<>:*|\"", r) {
			continue
		}
		out.WriteRune(r)
	}
	text := strings.TrimRight(out.String(), ". ")
	if regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(?:\..*)?$`).MatchString(text) {
		text = ""
	}
	if len(text) > 255 {
		text = text[:255]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}

// oauthQuota 将原 GiB 声明转换字节；null/-1 表示不限额，无效输入按原 catch(undefined) 忽略。
func oauthQuota(raw json.RawMessage) (*int64, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	if string(raw) == "null" {
		return nil, true
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, false
	}
	var n float64
	var e error
	switch v := value.(type) {
	case float64:
		n = v
	case string:
		if strings.TrimSpace(v) != "" {
			n, e = strconv.ParseFloat(strings.TrimSpace(v), 64)
		}
	case bool:
		if v {
			n = 1
		}
	default:
		return nil, false
	}
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < -1 || n > 9007199254740991 || math.Trunc(n) != n {
		return nil, false
	}
	if n == -1 {
		return nil, true
	}
	bytes := n * 1073741824
	if bytes >= float64(math.MaxInt64) {
		return nil, false
	}
	quota := int64(bytes)
	return &quota, true
}

// parseOAuthProfile 仅在原受信端点及声明校验后将 raw 按可选/catch 规则映射，配置中的声明名保持原样。
func parseOAuthProfile(raw json.RawMessage, c domain.OAuthConfig) (oauthProfile, error) {
	var claims map[string]json.RawMessage
	if json.Unmarshal(raw, &claims) != nil {
		return oauthProfile{}, errors.New("invalid OAuth profile")
	}
	profile := oauthProfile{subject: oauthString(claims, "sub", false), email: strings.ToLower(oauthString(claims, "email", true)), name: oauthString(claims, "name", true), given: oauthString(claims, "given_name", true), family: oauthString(claims, "family_name", true), preferred: oauthString(claims, "preferred_username", true), picture: oauthString(claims, "picture", false)}
	if profile.subject == "" {
		return profile, errors.New("invalid OAuth subject")
	}
	if raw, exists := claims[c.StorageLabelClaim]; exists && string(raw) != "null" {
		var label string
		if json.Unmarshal(raw, &label) == nil {
			profile.labelPresent = true
			if label != "" {
				label = oauthLabel(label)
				profile.label = &label
			}
		}
	}
	profile.quota, profile.quotaPresent = oauthQuota(claims[c.StorageQuotaClaim])
	raw, exists := claims[c.RoleClaim]
	if exists {
		var single string
		var roles []string
		if json.Unmarshal(raw, &single) == nil {
			if single != "" {
				roles = []string{single}
				profile.rolePresent = true
			}
		} else if string(raw) != "null" && json.Unmarshal(raw, &roles) == nil {
			profile.rolePresent = true
		}
		for _, role := range roles {
			if role == "admin" {
				profile.admin = true
			}
		}
	}
	return profile, nil
}

// synchronize 保留原角色先更新、配额/标签后更新的独立提交顺序；标签冲突忽略该字段，不覆盖其他用户。
func (s *OAuth) synchronize(ctx context.Context, user domain.User, p oauthProfile, c domain.OAuthConfig) (domain.User, error) {
	var e error
	if p.rolePresent && p.admin != user.IsAdmin {
		user, e = s.users.UpdateUser(ctx, user.ID, domain.UserPatch{Admin: &p.admin})
		if e != nil {
			return user, e
		}
	}
	patch := domain.UserPatch{}
	if c.StorageLabelClaim != "preferred_username" && p.labelPresent {
		same := p.label == nil && user.StorageLabel == nil || p.label != nil && user.StorageLabel != nil && *p.label == *user.StorageLabel
		if !same {
			allowed := true
			if p.label != nil && *p.label != "" {
				other, e := s.users.UserByStorageLabel(ctx, *p.label)
				if e != nil && !errors.Is(e, ports.ErrNotFound) {
					return user, e
				}
				allowed = e != nil || other.ID == user.ID
			}
			if allowed {
				patch.SetStorageLabel = true
				patch.StorageLabel = p.label
			}
		}
	}
	if p.quotaPresent {
		same := p.quota == nil && user.QuotaSize == nil || p.quota != nil && user.QuotaSize != nil && *p.quota == *user.QuotaSize
		if !same {
			patch.SetQuota = true
			patch.QuotaSize = p.quota
			patch.SyncQuotaUsage = p.quota != nil && *p.quota != 0
		}
	}
	if patch.SetStorageLabel || patch.SetQuota {
		return s.users.UpdateUser(ctx, user.ID, patch)
	}
	return user, nil
}

// Callback 在 ctx 下验证提供方并执行原 subject/email 关联及自动注册，device/app 资料只用于新会话。
func (s *OAuth) Callback(ctx context.Context, input domain.OAuthCallbackInput, deviceOS, deviceType string, appVersion *string) (LoginResult, error) {
	c, e := s.configuration(ctx)
	if e != nil {
		return LoginResult{}, e
	}
	if !c.Enabled {
		return LoginResult{}, fault(domain.Invalid, "OAuth is not enabled")
	}
	if e = oauthCallbackState(input); e != nil {
		return LoginResult{}, e
	}
	input.URL = oauthRedirect(c, input.URL)
	provider, e := s.provider.Profile(ctx, c, input)
	if e != nil {
		return LoginResult{}, oauthProfileError(e, "Failed to finish oauth")
	}
	profile, e := parseOAuthProfile(provider.Raw, c)
	if e != nil {
		return LoginResult{}, fault(domain.Internal, "Failed to finish oauth")
	}
	user, e := s.store.UserByOAuthSubject(ctx, profile.subject)
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return LoginResult{}, e
	}
	found := e == nil
	if !found && profile.email != "" {
		emailUser, e := s.users.UserByEmail(ctx, profile.email)
		if e == nil {
			if emailUser.OAuthID != nil && *emailUser.OAuthID != "" {
				return LoginResult{}, fault(domain.Invalid, "OAuth authentication failed")
			}
			user, e = s.store.SetOAuthSubject(ctx, emailUser.ID, &profile.subject)
			if e != nil {
				return LoginResult{}, e
			}
			found = true
		} else if !errors.Is(e, ports.ErrNotFound) {
			return LoginResult{}, e
		}
	}
	if found {
		user, e = s.synchronize(ctx, user, profile, c)
		if e != nil {
			return LoginResult{}, e
		}
	} else {
		if !c.AutoRegister {
			return LoginResult{}, fault(domain.Invalid, "OAuth authentication failed")
		}
		if profile.email == "" {
			return LoginResult{}, fault(domain.Invalid, "OAuth profile does not have an email address")
		}
		if !profile.admin {
			admin, e := s.users.HasAdmin(ctx)
			if e != nil {
				return LoginResult{}, e
			}
			if !admin {
				return LoginResult{}, fault(domain.Invalid, "The first registered account must the administrator.")
			}
		}
		name := profile.name
		if name == "" {
			name = strings.TrimSpace(profile.given + " " + profile.family)
		}
		if name == "" {
			name = profile.preferred
		}
		if name == "" {
			name = profile.email
		}
		quota := profile.quota
		if !profile.quotaPresent {
			quota, _ = oauthQuota(c.DefaultStorageQuota)
		}
		user, e = s.store.CreateOAuthUser(ctx, domain.OAuthNewUser{Email: profile.email, Name: name, Subject: profile.subject, Admin: profile.admin, Quota: quota, StorageLabel: profile.label})
		if e != nil {
			return LoginResult{}, e
		}
	}
	// 原版只补空头像，并保留登录前的用户快照；生成后不回填本次LoginResult，后续读取才看到新引用。
	if user.ProfileImagePath == "" && profile.picture != "" {
		data, imageErr := s.provider.Picture(ctx, profile.picture)
		if imageErr == nil {
			imageErr = s.images.SyncOAuth(ctx, user, data)
		}
		if imageErr != nil {
			// URL可能携带签名或凭据，日志只保留固定诊断，不回显提供方声明及底层URL。
			slog.Warn("Unable to sync OAuth profile picture")
		}
	}
	token, sum, e := secret()
	if e != nil {
		return LoginResult{}, e
	}
	if _, e = s.store.CreateOAuthSession(ctx, domain.OAuthSessionInput{UserID: user.ID, Hash: sum, DeviceOS: deviceOS, DeviceType: deviceType, AppVersion: appVersion, SID: provider.SID, IDToken: provider.IDToken}); e != nil {
		return LoginResult{}, e
	}
	metadata, e := s.users.UserMetadata(ctx, user.ID)
	if e != nil {
		return LoginResult{}, e
	}
	onboarded := false
	for _, m := range metadata {
		if m.Key == "onboarding" {
			var value struct {
				Onboarded bool `json:"isOnboarded"`
			}
			_ = json.Unmarshal(m.Value, &value)
			onboarded = value.Onboarded
		}
	}
	return LoginResult{User: user, Token: token, Onboarded: onboarded}, nil
}

// oauthProfileError 保留发现错误的显式 500；其余协议/验签失败统一使用原服务方法的错误文案。
func oauthProfileError(e error, message string) error {
	var faultValue *domain.Fault
	if errors.As(e, &faultValue) {
		return e
	}
	return fault(domain.Internal, message)
}

// oauthCallbackState 保留原 state 与 verifier 的验证顺序，不能因提供方未声明 PKCE 就跳过 verifier 必填。
func oauthCallbackState(input domain.OAuthCallbackInput) error {
	if input.State == "" {
		return fault(domain.Invalid, "OAuth state is missing")
	}
	if input.CodeVerifier == "" {
		return fault(domain.Invalid, "OAuth code verifier is missing")
	}
	return nil
}

// Link 验证 ctx/input 后只关联 actor 本人，按原顺序先更新当前会话再保存账号 subject；配置 enabled 不作为额外门禁。
func (s *OAuth) Link(ctx context.Context, actor domain.Actor, input domain.OAuthCallbackInput) (domain.User, error) {
	if e := oauthCallbackState(input); e != nil {
		return domain.User{}, e
	}
	c, e := s.configuration(ctx)
	if e != nil {
		return domain.User{}, e
	}
	provider, e := s.provider.Profile(ctx, c, input)
	if e != nil {
		return domain.User{}, oauthProfileError(e, "Failed to link oauth account")
	}
	profile, e := parseOAuthProfile(provider.Raw, c)
	if e != nil {
		return domain.User{}, fault(domain.Internal, "Failed to link oauth account")
	}
	other, e := s.store.UserByOAuthSubject(ctx, profile.subject)
	if e == nil && other.ID != actor.User.ID {
		return domain.User{}, fault(domain.Invalid, "This OAuth account has already been linked to another user.")
	}
	if e != nil && !errors.Is(e, ports.ErrNotFound) {
		return domain.User{}, e
	}
	if actor.Session != nil && (provider.SID != nil || provider.IDToken != nil) {
		if e = s.store.SetSessionOAuth(ctx, actor.Session.ID, provider.SID, provider.IDToken); e != nil {
			return domain.User{}, e
		}
	}
	return s.store.SetOAuthSubject(ctx, actor.User.ID, &profile.subject)
}

// Unlink 仅清空 actor 当前会话的提供方资料和账号关联；已有会话/API Key 保持有效。
func (s *OAuth) Unlink(ctx context.Context, actor domain.Actor) (domain.User, error) {
	if actor.Session != nil {
		if e := s.store.SetSessionOAuth(ctx, actor.Session.ID, nil, nil); e != nil {
			return domain.User{}, e
		}
	}
	return s.store.SetOAuthSubject(ctx, actor.User.ID, nil)
}

// Backchannel 验证 ctx 下真实退出令牌并按原 sub/sid 范围删除会话，逐个发送原 SessionDelete 事件。
func (s *OAuth) Backchannel(ctx context.Context, raw string) error {
	c, e := s.configuration(ctx)
	if e != nil {
		return e
	}
	if !c.Enabled {
		return fault(domain.Invalid, "Received backchannel logout request but OAuth is not enabled")
	}
	claims, e := s.provider.LogoutClaims(ctx, c, raw)
	if e != nil {
		return fault(domain.Invalid, "Error backchannel logout: token validation failed")
	}
	if claims.Subject == "" && claims.SID == "" {
		return fault(domain.Invalid, "Invalid logout token: it must contain either a sub or a sid claim")
	}
	ids, e := s.store.InvalidateOAuthSessions(ctx, claims.Subject, claims.SID)
	if e != nil {
		return e
	}
	for _, id := range ids {
		s.events.SessionDeleted(ctx, id)
	}
	return nil
}

// SessionIDToken 仅在删除会话前为原退出流程读取 actor 当前 provider token，不返回给普通资料 DTO。
func (s *OAuth) SessionIDToken(ctx context.Context, actor domain.Actor) (*string, error) {
	if actor.Session == nil {
		return nil, nil
	}
	return s.store.OAuthSessionToken(ctx, actor.Session.ID)
}

// LogoutRedirect 为 ctx 下原 authType 返回跳转地址；oauth 关闭或无端点时使用原登录地址，token 只加入实际提供方退出 URL。
func (s *OAuth) LogoutRedirect(ctx context.Context, authType string, idToken *string) (string, error) {
	if authType != "oauth" {
		return "/auth/login?autoLaunch=0", nil
	}
	c, e := s.configuration(ctx)
	if e != nil {
		return "", e
	}
	if !c.Enabled {
		return "/auth/login?autoLaunch=0", nil
	}
	endpoint := c.EndSessionEndpoint
	if endpoint == "" {
		endpoint, e = s.provider.LogoutEndpoint(ctx, c)
		if e != nil {
			return "", e
		}
	}
	if endpoint == "" {
		return "/auth/login?autoLaunch=0", nil
	}
	parsed, e := url.Parse(endpoint)
	if e != nil || !parsed.IsAbs() {
		return "", errors.New("invalid OAuth logout endpoint")
	}
	if idToken != nil && *idToken != "" {
		query := parsed.Query()
		query.Set("id_token_hint", *idToken)
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}
