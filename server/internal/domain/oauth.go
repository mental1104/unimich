package domain

import "encoding/json"

// OAuthConfig 保留原管理员配置名称；ClientSecret 只传给提供方，不能写入日志或 HTTP 响应。
type OAuthConfig struct {
	Enabled                 bool            `json:"enabled"`
	AutoRegister            bool            `json:"autoRegister"`
	ClientID                string          `json:"clientId"`
	ClientSecret            string          `json:"clientSecret"`
	IssuerURL               string          `json:"issuerUrl"`
	Scope                   string          `json:"scope"`
	Prompt                  string          `json:"prompt"`
	SigningAlgorithm        string          `json:"signingAlgorithm"`
	ProfileSigningAlgorithm string          `json:"profileSigningAlgorithm"`
	TokenEndpointAuthMethod string          `json:"tokenEndpointAuthMethod"`
	AllowInsecureRequests   bool            `json:"allowInsecureRequests"`
	Timeout                 int64           `json:"timeout"`
	MobileOverrideEnabled   bool            `json:"mobileOverrideEnabled"`
	MobileRedirectURI       string          `json:"mobileRedirectUri"`
	EndSessionEndpoint      string          `json:"endSessionEndpoint"`
	StorageLabelClaim       string          `json:"storageLabelClaim"`
	StorageQuotaClaim       string          `json:"storageQuotaClaim"`
	RoleClaim               string          `json:"roleClaim"`
	DefaultStorageQuota     json.RawMessage `json:"defaultStorageQuota"`
}

// OAuthAuthorizeInput 区分未提交与显式空状态；外部移动客户端可以自己持有 PKCE verifier。
type OAuthAuthorizeInput struct {
	RedirectURI          string
	State, CodeChallenge *string
}

// OAuthAuthorization 只在本次授权响应使用随机 state/verifier，nil verifier 不应覆写现有 Cookie。
type OAuthAuthorization struct {
	URL, State   string
	CodeVerifier *string
}

// OAuthCallbackInput 包含已从 DTO/Cookie 取出的状态与 verifier，URL 保留原回调查询参数。
type OAuthCallbackInput struct{ URL, State, CodeVerifier string }

// OAuthProviderProfile 仅包含受原 OIDC 端点传输与声明校验保护的提供方资料；Raw 不得直接记录或返回给普通客户端。
type OAuthProviderProfile struct {
	Raw          json.RawMessage
	SID, IDToken *string
}

// OAuthLogoutClaims 是经过签名/时间/issuer/audience 校验后的退出范围；空值不是全局撤销指令。
type OAuthLogoutClaims struct{ Subject, SID string }

// OAuthNewUser 是无本地密码的原自动注册输入；Quota/StorageLabel 已按原声明规则转换。
type OAuthNewUser struct {
	Email, Name, Subject string
	Admin                bool
	Quota                *int64
	StorageLabel         *string
}

// OAuthSessionInput 只保存会话哈希与必要提供方令牌；原始登录 token 由应用单次返回。
type OAuthSessionInput struct {
	UserID                   string
	Hash                     []byte
	DeviceOS, DeviceType     string
	AppVersion, SID, IDToken *string
}
