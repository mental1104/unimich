// Package futobackend 执行原云后端探测与 opt-in 遥测，不运行 TypeScript API 或日志输出凭据。
package futobackend

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// BaseURLSource 只提供原公开发现根地址，不依赖具体连接数解析实现。
type BaseURLSource interface {
	// BaseURL 使用 ctx 读取公开发现根，失败返回错误，不返回虚假默认服务地址。
	BaseURL(context.Context) (string, error)
}

// Client 持有本代 HTTP transport 与异步遥测任务；生命周期跟随 API，关闭时不遗留请求。
type Client struct {
	ctx       context.Context
	cancel    context.CancelFunc
	store     ports.FutoBackendStore
	discovery BaseURLSource
	http      *http.Client
	transport *http.Transport
	waiting   sync.WaitGroup
	mutex     sync.Mutex
	closed    bool
	proxy     *resticProxyPool
}

// New 注入 parent/store/discovery；extraCA 对应原 NODE_EXTRA_CA_CERTS，失败保持系统根证书，绝不关闭 TLS 验证。
func New(parent context.Context, store ports.FutoBackendStore, discovery BaseURLSource, extraCA string) *Client {
	ctx, cancel := context.WithCancel(parent)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if extraCA != "" {
		if data, e := os.ReadFile(extraCA); e == nil {
			roots, e := x509.SystemCertPool()
			if e != nil {
				roots = x509.NewCertPool()
			}
			if roots.AppendCertsFromPEM(data) {
				transport.TLSClientConfig = &tls.Config{RootCAs: roots}
			}
		}
	}
	return &Client{ctx: ctx, cancel: cancel, store: store, discovery: discovery, transport: transport, http: &http.Client{Transport: transport, CheckRedirect: redirect}, proxy: newResticProxyPool(ctx, "restic-proxy")}
}

// origin 将 URL 的默认端口归一化，供原 fetch 跨 origin 凭据剥离规则使用。
func origin(u *url.URL) string {
	port := u.Port()
	if port != "" {
		if number, e := strconv.Atoi(port); e == nil {
			port = strconv.Itoa(number)
		}
	}
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else if u.Scheme == "http" {
			port = "80"
		}
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// redirect 保留原 fetch 的 20 次跳转限制；跨 origin 后 Cookie/Authorization 不能被 Go 自动重新加回。
func redirect(request *http.Request, via []*http.Request) error {
	if e := checkFetchURL(request.URL); e != nil {
		return e
	}
	if len(via) > 20 {
		return errors.New("backup provider redirect limit exceeded")
	}
	for _, previous := range via {
		if origin(previous.URL) != origin(request.URL) {
			request.Header.Del("Cookie")
			request.Header.Del("Authorization")
			request.Header.Del("Proxy-Authorization")
			break
		}
	}
	return nil
}

// Close 取消本代出站请求、等待已受理遥测并释放 idle 连接；调用者先停止接收新 API 请求。
func (c *Client) Close() {
	c.mutex.Lock()
	c.closed = true
	c.cancel()
	c.mutex.Unlock()
	c.waiting.Wait()
	c.proxy.close()
	c.transport.CloseIdleConnections()
}

// SetBandwidth 同步本代代理启动配置和运行中控制帧，不修改数据库或发出提供方请求。
func (c *Client) SetBandwidth(value domain.FutoBandwidth) { c.proxy.setBandwidth(value) }

// tokenString 保留原模板字符串对已有 JSON 认证值的转换；返回值只用于 Cookie，不进入响应/日志。
func tokenString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "undefined"
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "undefined"
	}
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			if item == nil {
				continue
			}
			data, _ := json.Marshal(item)
			items[i] = tokenString(data)
		}
		return strings.Join(items, ",")
	default:
		return "[object Object]"
	}
}

// request 在 ctx 下按原 joinUrl 及 Cookie/Accept 访问 configuration 指定的提供方路径。
// body 为原 JSON 请求；URL 缺失/null 才使用公开发现，不把空字符串错误地当成默认地址。
func (c *Client) request(ctx context.Context, configuration domain.FutoBackendConfiguration, method, path string, body []byte) (*http.Response, error) {
	accept := "*/*"
	if method == "GET" {
		accept = "application/json"
	}
	return c.requestAccept(ctx, configuration, method, path, body, accept)
}

// requestAccept 在 ctx 下复用原 URL/Cookie/重定向规则，accept 区分 SDK fetchJson 和 fetchText。
func (c *Client) requestAccept(ctx context.Context, configuration domain.FutoBackendConfiguration, method, path string, body []byte, accept string) (*http.Response, error) {
	var base string
	raw := bytes.TrimSpace(configuration.URL)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		var e error
		base, e = c.discovery.BaseURL(ctx)
		if e != nil {
			return nil, e
		}
	} else if e := json.Unmarshal(raw, &base); e != nil {
		return nil, e
	}
	target := strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
	parsed, e := url.Parse(strings.TrimSpace(target))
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
	request.Header.Set("Accept", accept)
	request.Header.Set("Cookie", "yucca-access-token="+tokenString(configuration.AccessToken))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(request)
}

// Online 对真实 /api/auth 执行原 SDK fetchJson/ok：仅 200/201/202/204 成功，错误按原可序列化字段返回。
// 网络/JSON 解析错误在 JavaScript 中是无可枚举字段的 Error，因此保留 {}，而不是泄露 Go 错误或凭据。
func (c *Client) Online(ctx context.Context, configuration domain.FutoBackendConfiguration) json.RawMessage {
	response, e := c.request(ctx, configuration, "GET", "/api/auth", nil)
	if e != nil {
		return json.RawMessage(`{}`)
	}
	defer response.Body.Close()
	body, e := io.ReadAll(response.Body)
	if e != nil {
		return json.RawMessage(`{}`)
	}
	var data any = string(body)
	if strings.Contains(response.Header.Get("Content-Type"), "json") {
		data = nil
		if len(body) > 0 {
			if e = json.Unmarshal(body, &data); e != nil {
				return json.RawMessage(`{}`)
			}
		}
	}
	switch response.StatusCode {
	case 200, 201, 202, 204:
		return nil
	}
	value, _ := json.Marshal(map[string]any{"status": response.StatusCode, "data": data, "headers": map[string]any{}})
	return value
}

// CreatedBackend 按原异步语义，仅在 telemetry 键存在且固定云后端为 yucca 时发送创建摘要。
// 不发送本地 path、原 API 凭据或其他后端配置；提供方失败不回滚已提交后端。
func (c *Client) CreatedBackend(id string) {
	c.RepositoryTelemetry("Created backend", map[string]any{"backendId": id, "type": "local"})
}

// RepositoryTelemetry 复用原 opt-in 固定云后端；data 在进入 goroutine 前复制，版本由原包版本覆盖。
// 出站请求属于 Client 生命周期，关闭时取消并等待，不将错误或输入路径写入运行日志。
func (c *Client) RepositoryTelemetry(summary string, data map[string]any) {
	c.structuredLog(summary, data, false)
}

// BootstrapErrorTelemetry 按原 force=true 语义发送用户主动要求的错误；无错误时省略 error 键，保持 JS undefined 行为。
func (c *Client) BootstrapErrorTelemetry(detail *domain.FutoBootstrapError) {
	data := map[string]any{}
	if detail != nil {
		data["error"] = *detail
	}
	c.structuredLog("Bootstrap error", data, true)
}

// structuredLog 在启动 goroutine 前复制 data；force 只用于显式错误上报，关闭时统一取消并等待所有出站请求。
func (c *Client) structuredLog(summary string, data map[string]any, force bool) {
	payload := make(map[string]any, len(data)+1)
	for k, v := range data {
		payload[k] = v
	}
	payload["version"] = "1.18.1"
	c.mutex.Lock()
	if c.closed {
		c.mutex.Unlock()
		return
	}
	c.waiting.Add(1)
	c.mutex.Unlock()
	go func() {
		defer c.waiting.Done()
		var raw json.RawMessage
		var e error
		if force {
			raw, e = c.store.FutoForcedTelemetryBackend(c.ctx)
		} else {
			raw, e = c.store.FutoTelemetryBackend(c.ctx)
		}
		if e != nil || len(raw) == 0 {
			return
		}
		var config domain.FutoBackendConfiguration
		if json.Unmarshal(raw, &config) != nil || config.Type != "yucca" {
			return
		}
		body, _ := json.Marshal(map[string]any{"summary": summary, "data": payload})
		response, e := c.request(c.ctx, config, "POST", "/api/metrics/submit/log", body)
		if e != nil {
			return
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)
	}()
}
