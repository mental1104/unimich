package futobackend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// discoveryFixture 仅为适配器 HTTP 测试提供发现根，业务 API 验收仍使用独立真实容器。
type discoveryFixture string

// BaseURL 返回测试 HTTP 服务根地址，不读取全局环境或公网配置。
func (d discoveryFixture) BaseURL(context.Context) (string, error) { return string(d), nil }

// TestDefaultDiscoveryAuthHTTP 验证 URL 缺失时实际访问发现根，沿用原 Cookie 和 Accept；不是实网发现/云登录验收。
func TestDefaultDiscoveryAuthHTTP(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != "GET" || r.URL.Path != "/api/auth" || r.Header.Get("Cookie") != "yucca-access-token=synthetic1970" || r.Header.Get("Accept") != "application/json" {
			t.Error("unexpected provider request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"features":{}}`))
	}))
	defer server.Close()
	client := New(context.Background(), nil, discoveryFixture(server.URL), "")
	defer client.Close()
	if failure := client.Online(context.Background(), domain.FutoBackendConfiguration{Type: "yucca", AccessToken: json.RawMessage(`"synthetic1970"`)}); failure != nil {
		t.Fatal("default discovery request failed")
	}
	if !called {
		t.Fatal("provider was not called")
	}
}

// recordingTransport 记录是否发生 HTTP 发送，始终本地响应，不允许测试意外连接 NAS 的拒绝端口。
type recordingTransport struct{ calls int }

// RoundTrip 只增加请求计数并返回本地成功正文，输入不会发送给任何真实网络服务。
func (t *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls++
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
}

// TestFetchCredentialAndPortRejectionBeforeTransport 证明 URL 凭据/原拒绝端口不会带 Cookie 到达 transport。
func TestFetchCredentialAndPortRejectionBeforeTransport(t *testing.T) {
	client := New(context.Background(), nil, discoveryFixture("http://unused.invalid"), "")
	defer client.Close()
	transport := &recordingTransport{}
	client.http.Transport = transport
	for _, base := range []string{"http://synthetic1970:blocked@example.invalid", "http://example.invalid:25", "http://example.invalid:6000", "http://example.invalid:10080"} {
		raw, _ := json.Marshal(base)
		failure := client.Online(context.Background(), domain.FutoBackendConfiguration{Type: "yucca", URL: raw})
		if string(failure) != "{}" {
			t.Fatal("fetch restriction not preserved")
		}
	}
	if transport.calls != 0 {
		t.Fatal("restricted URL reached HTTP transport")
	}
	raw, _ := json.Marshal("http://example.invalid:2283")
	if client.Online(context.Background(), domain.FutoBackendConfiguration{Type: "yucca", URL: raw}) != nil || transport.calls != 1 {
		t.Fatal("valid HTTP provider was rejected")
	}
}
