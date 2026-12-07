package futobackend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// AuthEndpoint 在 ctx 下复用原公开发现缓存，不使用用户传入的 endpoint 或关闭证书校验。
func (c *Client) AuthEndpoint(ctx context.Context) (string, error) { return c.discovery.BaseURL(ctx) }

// authCall 按原 SDK 调用 endpoint/path，authenticated 只在身份/票据/adoption 时附 Cookie；body 不进入日志。
// text 指定原 fetchText，不因服务端 JSON MIME 而误解析 adoption 正文。
func (c *Client) authCall(ctx context.Context, endpoint, method, path string, body json.RawMessage, token json.RawMessage, authenticated, text bool) (json.RawMessage, error) {
	parsed, e := url.Parse(strings.TrimSpace(strings.TrimRight(endpoint, "/") + "/" + strings.TrimLeft(path, "/")))
	if e != nil {
		return nil, e
	}
	if e = checkFetchURL(parsed); e != nil {
		return nil, e
	}
	request, e := http.NewRequestWithContext(ctx, method, parsed.String(), bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	accept := "application/json"
	if text {
		accept = "*/*"
	}
	request.Header.Set("Accept", accept)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if authenticated {
		request.Header.Set("Cookie", "yucca-access-token="+tokenString(token))
	}
	response, e := c.http.Do(request)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	raw, e := io.ReadAll(response.Body)
	if e != nil {
		return nil, e
	}
	switch response.StatusCode {
	case 200, 201, 202, 204:
	default:
		return nil, &domain.FutoProviderFailure{Status: response.StatusCode}
	}
	if text || !strings.Contains(response.Header.Get("Content-Type"), "json") {
		return domain.FutoJSON(string(raw))
	}
	if len(raw) == 0 {
		return json.RawMessage("null"), nil
	}
	if !json.Valid(raw) {
		return nil, errors.New("backup authentication provider JSON is invalid")
	}
	return raw, nil
}

// DeviceAuthorize 在 ctx 下执行不含云 Cookie 的原设备授权 POST。
func (c *Client) DeviceAuthorize(ctx context.Context, endpoint string) (json.RawMessage, error) {
	return c.authCall(ctx, endpoint, "POST", "/api/auth/oidc/device/authorize", nil, nil, false, false)
}

// DevicePoll 在 ctx 下发送原 code，connect 模式只使用实例自己的 type/name，identity 模式不附这两个字段。
func (c *Client) DevicePoll(ctx context.Context, endpoint, code, name string, identity bool) (json.RawMessage, error) {
	path := "/api/auth/oidc/device/token"
	var body json.RawMessage
	if identity {
		path = "/api/auth/oidc/device/identity/token"
		body, _ = domain.FutoJSON(struct {
			Code string `json:"deviceCode"`
		}{code})
	} else {
		body, _ = domain.FutoJSON(struct {
			Code string `json:"deviceCode"`
			Type string `json:"connectionType"`
			Name string `json:"connectionName"`
		}{code, "immich", name})
	}
	return c.authCall(ctx, endpoint, "POST", path, body, nil, false, false)
}

// CloudIdentity 在 ctx 下用当前 token 读取原 /api/auth，凭据仅出现在 HTTP Cookie。
func (c *Client) CloudIdentity(ctx context.Context, endpoint string, token json.RawMessage) (json.RawMessage, error) {
	return c.authCall(ctx, endpoint, "GET", "/api/auth", nil, token, true, false)
}

// AdoptRepositories 在 ctx 下保留远端 connection 路径编码与 remote ids；失败由上层 best-effort 处理。
func (c *Client) AdoptRepositories(ctx context.Context, endpoint string, token, connection json.RawMessage, ids []string) error {
	body, _ := domain.FutoJSON(struct {
		IDs []string `json:"repositoryIds"`
	}{ids})
	_, e := c.authCall(ctx, endpoint, "POST", "/api/connections/"+url.PathEscape(tokenString(connection))+"/adopt", body, token, true, true)
	return e
}

// AuthTicket 为 config 的真实云仓库 remoteID 请求 action 票据；local/S3 保留原未实现错误。
func (c *Client) AuthTicket(ctx context.Context, config domain.FutoBackendConfiguration, action, remoteID string) (json.RawMessage, error) {
	if config.Type != "yucca" {
		return nil, errors.New("invalid backend for authentication ticket")
	}
	endpoint := ""
	if len(config.URL) == 0 || bytes.Equal(bytes.TrimSpace(config.URL), []byte("null")) {
		var e error
		endpoint, e = c.discovery.BaseURL(ctx)
		if e != nil {
			return nil, e
		}
	} else if e := json.Unmarshal(config.URL, &endpoint); e != nil {
		return nil, e
	}
	body, _ := domain.FutoJSON(struct {
		Action string `json:"action"`
		ID     string `json:"repositoryId"`
	}{action, remoteID})
	return c.authCall(ctx, endpoint, "POST", "/api/auth/ticket", body, config.AccessToken, true, false)
}
