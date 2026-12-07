// Package oidc 执行真实 OIDC 授权与验签，不访问 TypeScript API，也不接受客户端提交的验证公钥。
package oidc

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	coreoidc "github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"golang.org/x/oauth2"
	"hash"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

// Provider 保存进程的额外 CA 路径，所有请求有独立取消上下文及原配置超时，不缓存用户凭据。
type Provider struct{ extraCA string }

// New 为原 NODE_EXTRA_CA_CERTS 创建提供方；空路径沿用系统信任，不关闭 TLS 校验。
func New(extraCA string) *Provider { return &Provider{extraCA: extraCA} }

// secureTransport 在 base 发送前强制原 HTTPS 策略；allowHTTP 只来自管理员 allowInsecureRequests 配置。
type secureTransport struct {
	base      http.RoundTripper
	allowHTTP bool
}

// RoundTrip 拒绝原配置不允许的明文 URL，包括发现文档给出的 JWKS/token/userinfo/重定向地址。
func (t secureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" && !(t.allowHTTP && r.URL.Scheme == "http") {
		return nil, errors.New("OAuth endpoint must use HTTPS")
	}
	return t.base.RoundTrip(r)
}

// discovered 保存本次真实发现结果、受限 HTTP 客户端及 OAuth 库配置，不保留跨请求的授权码。
type discovered struct {
	transport *http.Transport
	provider  *coreoidc.Provider
	metadata  metadata
	client    *http.Client
	oauth     oauth2.Config
	config    domain.OAuthConfig
}

// metadata 是原流程需要的提供方公开字段，不把未可信 JSON 直接当内部配置使用。
type metadata struct {
	Issuer     string   `json:"issuer"`
	JWKS       string   `json:"jwks_uri"`
	UserInfo   string   `json:"userinfo_endpoint"`
	EndSession string   `json:"end_session_endpoint"`
	PKCE       []string `json:"code_challenge_methods_supported"`
}

// discover 在 ctx 下读取 c 的真实 OIDC 元数据；原 timeout 单位沿用冻结 openid-client 的秒，不静默更正已有配置语义。
func (p *Provider) discover(ctx context.Context, c domain.OAuthConfig) (*discovered, error) {
	transport, e := p.pictureTransport()
	if e != nil {
		return nil, e
	}
	client := &http.Client{Transport: secureTransport{base: transport, allowHTTP: c.AllowInsecureRequests}, Timeout: time.Duration(c.Timeout) * time.Second}
	provider, e := coreoidc.NewProvider(coreoidc.ClientContext(ctx, client), c.IssuerURL)
	if e != nil {
		transport.CloseIdleConnections()
		return nil, &domain.Fault{Kind: domain.Internal, Message: "Error in OAuth discovery: " + e.Error()}
	}
	var m metadata
	if e = provider.Claims(&m); e != nil {
		return nil, e
	}
	endpoint := provider.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	secret := c.ClientSecret
	if secret == "" || c.TokenEndpointAuthMethod == "none" {
		secret = ""
	} else if c.TokenEndpointAuthMethod == "client_secret_basic" {
		endpoint.AuthStyle = oauth2.AuthStyleInHeader
		client.Transport = basicTransport{base: client.Transport, endpoint: endpoint.TokenURL, clientID: c.ClientID, secret: c.ClientSecret}
	}
	return &discovered{transport: transport, provider: provider, metadata: m, client: client, config: c, oauth: oauth2.Config{ClientID: c.ClientID, ClientSecret: secret, Scopes: strings.Fields(c.Scope), Endpoint: endpoint}}, nil
}

// randomText 返回 32 个密码学随机字节的无填充 base64url；失败时不能退化成时间或可预测状态。
func randomText() (string, error) {
	data := make([]byte, 32)
	if _, e := rand.Read(data); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// Authorize 在 ctx 下真实发现提供方并根据 input 生成 state 和 S256，外部 challenge 非空时不生成 verifier Cookie。
func (p *Provider) Authorize(ctx context.Context, c domain.OAuthConfig, input domain.OAuthAuthorizeInput) (domain.OAuthAuthorization, error) {
	d, e := p.discover(ctx, c)
	if e != nil {
		return domain.OAuthAuthorization{}, e
	}
	defer d.transport.CloseIdleConnections()
	state := ""
	if input.State == nil {
		state, e = randomText()
		if e != nil {
			return domain.OAuthAuthorization{}, e
		}
	} else {
		state = *input.State
	}
	challenge := ""
	var verifier *string
	if input.CodeChallenge != nil {
		challenge = *input.CodeChallenge
	}
	if challenge == "" {
		value, e := randomText()
		if e != nil {
			return domain.OAuthAuthorization{}, e
		}
		verifier = &value
		sum := sha256.Sum256([]byte(value))
		challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	}
	d.oauth.RedirectURL = input.RedirectURI
	options := []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("scope", c.Scope)}
	if c.Prompt != "" {
		options = append(options, oauth2.SetAuthURLParam("prompt", c.Prompt))
	}
	if slices.Contains(d.metadata.PKCE, "S256") {
		options = append(options, oauth2.SetAuthURLParam("code_challenge", challenge), oauth2.SetAuthURLParam("code_challenge_method", "S256"))
	}
	return domain.OAuthAuthorization{URL: d.oauth.AuthCodeURL(state, options...), State: state, CodeVerifier: verifier}, nil
}

// symmetricKeySet 使用已配置 client secret 验证 HMAC；算法已由上层单一允许列表限定，不能用公钥作为 HMAC 密钥。
type symmetricKeySet struct {
	secret    []byte
	algorithm jose.SignatureAlgorithm
}

// VerifySignature 校验 raw 的原 HMAC 签名并返回原 payload；ctx 取消时停止，不读取未经验证的声明。
func (k symmetricKeySet) VerifySignature(ctx context.Context, raw string) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if _, e := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{k.algorithm}); e != nil {
		return nil, e
	}
	pieces := strings.Split(raw, ".")
	if len(pieces) != 3 {
		return nil, errors.New("invalid OAuth JWT")
	}
	signature, e := base64.RawURLEncoding.DecodeString(pieces[2])
	if e != nil {
		return nil, e
	}
	var algorithm func() hash.Hash
	// 原 Node jose 接受已配置的短 client secret；使用标准库常量时间 HMAC 比较保留该行为，不做填充或密钥转换。
	switch string(k.algorithm) {
	case "HS256":
		algorithm = sha256.New
	case "HS384":
		algorithm = sha512.New384
	case "HS512":
		algorithm = sha512.New
	default:
		return nil, errors.New("invalid OAuth HMAC algorithm")
	}
	verifier := hmac.New(algorithm, k.secret)
	_, _ = verifier.Write([]byte(pieces[0] + "." + pieces[1]))
	if !hmac.Equal(signature, verifier.Sum(nil)) {
		return nil, errors.New("invalid OAuth HMAC signature")
	}
	return base64.RawURLEncoding.DecodeString(pieces[1])
}

// keys 为 algorithm 选择原 secret 或发现的远程 JWKS，ctx 的 HTTP 客户端强制既有传输策略。
func (d *discovered) keys(ctx context.Context, algorithm string) (coreoidc.KeySet, error) {
	if strings.HasPrefix(algorithm, "HS") {
		return symmetricKeySet{secret: []byte(d.config.ClientSecret), algorithm: jose.SignatureAlgorithm(algorithm)}, nil
	}
	if d.metadata.JWKS == "" {
		return nil, errors.New("missing OAuth JWKS URI")
	}
	return coreoidc.NewRemoteKeySet(coreoidc.ClientContext(ctx, d.client), d.metadata.JWKS), nil
}

// verifiedClaims 限制单个原算法、验证真实签名后解析 JSON；alg=none 或未配置算法不会自动获准。
func (d *discovered) verifiedClaims(ctx context.Context, raw, algorithm string) (map[string]json.RawMessage, error) {
	if algorithm == "" || algorithm == "none" {
		return nil, errors.New("invalid OAuth signing algorithm")
	}
	if _, e := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.SignatureAlgorithm(algorithm)}); e != nil {
		return nil, e
	}
	keys, e := d.keys(ctx, algorithm)
	if e != nil {
		return nil, e
	}
	payload, e := keys.VerifySignature(ctx, raw)
	if e != nil {
		return nil, e
	}
	var claims map[string]json.RawMessage
	if e = json.Unmarshal(payload, &claims); e != nil || claims == nil {
		return nil, errors.New("invalid OAuth claims")
	}
	return claims, nil
}

// claimText 将声明 name 严格读取为字符串；空缺或其他类型返回空字符串，调用者决定是否必填。
func claimText(claims map[string]json.RawMessage, name string) string {
	var value string
	_ = json.Unmarshal(claims[name], &value)
	return value
}

// validateClaims 按原 issuer/audience/时间检查声明；requiredID 为真要求 ID token 的 sub/iat/exp。
// logout 使用 maxAge 约束 iat，保留原五秒容忍；不把未签名声明传入该函数。
func (d *discovered) validateClaims(claims map[string]json.RawMessage, requiredID, logout bool) error {
	if claimText(claims, "iss") != d.metadata.Issuer {
		return errors.New("invalid OAuth issuer")
	}
	var audience []string
	var single string
	if json.Unmarshal(claims["aud"], &single) == nil {
		audience = []string{single}
	} else {
		_ = json.Unmarshal(claims["aud"], &audience)
	}
	if !slices.Contains(audience, d.config.ClientID) {
		return errors.New("invalid OAuth audience")
	}
	if len(audience) > 1 && claimText(claims, "azp") != d.config.ClientID && requiredID {
		return errors.New("invalid OAuth authorized party")
	}
	if azp := claimText(claims, "azp"); azp != "" && azp != d.config.ClientID && requiredID {
		return errors.New("invalid OAuth authorized party")
	}
	tolerance := float64(30)
	if logout {
		tolerance = 5
	}
	now := float64(time.Now().Unix())
	for _, name := range []string{"exp", "iat", "nbf"} {
		raw, exists := claims[name]
		if !exists {
			if requiredID && (name == "exp" || name == "iat") || logout && name == "iat" {
				return errors.New("missing OAuth timestamp")
			}
			continue
		}
		var stamp float64
		if json.Unmarshal(raw, &stamp) != nil {
			return errors.New("invalid OAuth timestamp")
		}
		if name == "exp" && stamp <= now-tolerance || name == "nbf" && stamp > now+tolerance || logout && name == "iat" && (stamp > now+tolerance || stamp < now-120-tolerance) {
			return errors.New("invalid OAuth token time")
		}
	}
	if requiredID && claimText(claims, "sub") == "" {
		return errors.New("missing OAuth subject")
	}
	return nil
}

// endpointClaims 只解析本次真实 token/userinfo 端点直接返回的 JWT，保留原 openid-client 未启用 nonRepudiation 的语义。
// 原流程依赖受限 HTTPS（或管理员明确允许的 HTTP）及 PKCE 传输信任，仍检查算法/声明；外部提交的退出令牌必须调用 verifiedClaims。
func endpointClaims(raw, algorithm string) (map[string]json.RawMessage, error) {
	if algorithm == "" || algorithm == "none" {
		return nil, errors.New("invalid OAuth endpoint algorithm")
	}
	if _, e := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.SignatureAlgorithm(algorithm)}); e != nil {
		return nil, e
	}
	pieces := strings.Split(raw, ".")
	if len(pieces) != 3 {
		return nil, errors.New("invalid OAuth endpoint JWT")
	}
	payload, e := base64.RawURLEncoding.DecodeString(pieces[1])
	if e != nil {
		return nil, e
	}
	var claims map[string]json.RawMessage
	if e = json.Unmarshal(payload, &claims); e != nil || claims == nil {
		return nil, errors.New("invalid OAuth endpoint claims")
	}
	return claims, nil
}

// Profile 在 ctx 下验证 input 状态和 code，向真实端点交换 token 并校验原 JWT 算法/声明；缺少 email 时读取 userinfo。
func (p *Provider) Profile(ctx context.Context, c domain.OAuthConfig, input domain.OAuthCallbackInput) (domain.OAuthProviderProfile, error) {
	d, e := p.discover(ctx, c)
	if e != nil {
		return domain.OAuthProviderProfile{}, e
	}
	defer d.transport.CloseIdleConnections()
	fail := func() (domain.OAuthProviderProfile, error) {
		return domain.OAuthProviderProfile{}, errors.New("OAuth login failed")
	}
	callback, e := url.Parse(input.URL)
	if e != nil || !callback.IsAbs() {
		return fail()
	}
	query := callback.Query()
	if len(query["state"]) != 1 || query.Get("state") != input.State || query.Get("error") != "" || len(query["code"]) != 1 || query.Get("code") == "" {
		return fail()
	}
	redirect := *callback
	redirect.RawQuery = ""
	redirect.ForceQuery = false
	redirect.Fragment = ""
	d.oauth.RedirectURL = redirect.String()
	options := []oauth2.AuthCodeOption{}
	if slices.Contains(d.metadata.PKCE, "S256") {
		options = append(options, oauth2.VerifierOption(input.CodeVerifier))
	}
	token, e := d.oauth.Exchange(coreoidc.ClientContext(ctx, d.client), query.Get("code"), options...)
	if e != nil || token.AccessToken == "" || !strings.EqualFold(token.TokenType, "bearer") {
		return fail()
	}
	var profile map[string]json.RawMessage
	var sid, idToken *string
	if raw, ok := token.Extra("id_token").(string); ok && raw != "" {
		claims, e := endpointClaims(raw, c.SigningAlgorithm)
		if e != nil || d.validateClaims(claims, true, false) != nil {
			return fail()
		}
		if nonce, exists := claims["nonce"]; exists && domain.JSONTruthy(nonce) {
			return fail()
		}
		idToken = &raw
		if value := claimText(claims, "sid"); value != "" {
			sid = &value
		}
		if _, exists := claims["email"]; exists {
			profile = claims
		}
	}
	if profile == nil {
		if d.metadata.UserInfo == "" {
			return fail()
		}
		request, e := http.NewRequestWithContext(ctx, "GET", d.metadata.UserInfo, nil)
		if e != nil {
			return fail()
		}
		request.Header.Set("Authorization", "Bearer "+token.AccessToken)
		response, e := d.client.Do(request)
		if e != nil {
			return fail()
		}
		defer response.Body.Close()
		data, e := io.ReadAll(io.LimitReader(response.Body, 10*1024*1024+1))
		if e != nil || response.StatusCode != 200 || len(data) > 10*1024*1024 {
			return fail()
		}
		kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if kind == "application/jwt" {
			algorithm := c.ProfileSigningAlgorithm
			if algorithm == "none" {
				algorithm = "RS256"
			}
			profile, e = endpointClaims(string(data), algorithm)
			if e != nil || d.validateClaims(profile, false, false) != nil {
				return fail()
			}
		} else {
			if c.ProfileSigningAlgorithm != "none" && c.ProfileSigningAlgorithm != "" {
				return fail()
			}
			if json.Unmarshal(data, &profile) != nil {
				return fail()
			}
		}
	}
	if claimText(profile, "sub") == "" {
		return fail()
	}
	raw, e := json.Marshal(profile)
	return domain.OAuthProviderProfile{Raw: raw, SID: sid, IDToken: idToken}, e
}

// LogoutClaims 在 ctx 下真实验签并保留原事件、nonce 真值及两分钟时效规则；空范围交给应用返回原 400。
func (p *Provider) LogoutClaims(ctx context.Context, c domain.OAuthConfig, raw string) (domain.OAuthLogoutClaims, error) {
	d, e := p.discover(ctx, c)
	if e != nil {
		return domain.OAuthLogoutClaims{}, e
	}
	defer d.transport.CloseIdleConnections()
	claims, e := d.verifiedClaims(ctx, raw, c.SigningAlgorithm)
	if e != nil {
		return domain.OAuthLogoutClaims{}, e
	}
	if e = d.validateClaims(claims, false, true); e != nil {
		return domain.OAuthLogoutClaims{}, e
	}
	var events map[string]json.RawMessage
	if json.Unmarshal(claims["events"], &events) != nil || !domain.JSONTruthy(events["http://schemas.openid.net/event/backchannel-logout"]) || domain.JSONTruthy(claims["nonce"]) {
		return domain.OAuthLogoutClaims{}, errors.New("invalid OAuth logout event")
	}
	return domain.OAuthLogoutClaims{Subject: claimText(claims, "sub"), SID: claimText(claims, "sid")}, nil
}

// LogoutEndpoint 通过 ctx 发现原 end_session_endpoint；无配置返回空串，由应用选择原登录地址。
func (p *Provider) LogoutEndpoint(ctx context.Context, c domain.OAuthConfig) (string, error) {
	d, e := p.discover(ctx, c)
	if e != nil {
		return "", e
	}
	defer d.transport.CloseIdleConnections()
	return d.metadata.EndSession, nil
}

// pictureTransport 按系统根证书及原额外CA创建独立Transport，调用方负责关闭空闲连接。
// OIDC与公开头像共享信任来源，但只有OIDC另套明文端点限制。
func (p *Provider) pictureTransport() (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if p.extraCA != "" {
		data, e := os.ReadFile(p.extraCA)
		if e != nil {
			return nil, e
		}
		roots, e := x509.SystemCertPool()
		if e != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(data) {
			return nil, errors.New("invalid OAuth CA bundle")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return transport, nil
}
