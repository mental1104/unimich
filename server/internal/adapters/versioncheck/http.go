package versioncheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/mental1104/immich/server/internal/ports"
)

// Source 是原 ServerInfoRepository.getLatestRelease 的 HTTP 边界，不安装 Node 或执行外部程序。
type Source struct {
	client   *http.Client
	endpoint string
}

// fetchError 保持原外层固定错误文本，并通过 Unwrap 保留网络/解析根因用于诊断。
type fetchError struct{ cause error }

// Error 返回原 getLatestRelease 对调用者暴露的固定 message。
func (e *fetchError) Error() string { return "Failed to fetch latest release" }

// Unwrap 返回实际 HTTP/JSON 根因，不把临时传输错误误标为不可恢复。
func (e *fetchError) Unwrap() error { return e.cause }

// NewSource 借用 client 的传输配置；nil 使用标准客户端，endpoint 空时沿用原生产发布服务。
// 客户端复制后补默认 20 次重定向上限，不修改全局客户端或加入额外重试。
func NewSource(client *http.Client, endpoint string) *Source {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	if copy.CheckRedirect == nil {
		copy.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) > 20 {
				return errors.New("redirect count exceeded")
			}
			return nil
		}
	}
	if endpoint == "" {
		endpoint = "https://version.immich.cloud/version"
	}
	return &Source{&copy, endpoint}
}

// LatestWorkerRelease 在 ctx 下按原 stable/rc 查询 channel，返回未提前校验的 version/published_at JSON 字段。
// HTTP 非 2xx、URL、读流和 JSON 错误均保留原固定外层错误；不写元数据或通知。
func (s *Source) LatestWorkerRelease(ctx context.Context, channel string) (ports.WorkerLatestRelease, error) {
	value, err := s.fetch(ctx, channel)
	if err != nil {
		return ports.WorkerLatestRelease{}, &fetchError{err}
	}
	return value, nil
}

// fetch 执行一次原 fetch 等价的请求并完整解析响应；省略字段保持 nil，以便原后续 JSON 写入也省略。
func (s *Source) fetch(ctx context.Context, channel string) (ports.WorkerLatestRelease, error) {
	endpoint, err := url.Parse(s.endpoint)
	if err != nil {
		return ports.WorkerLatestRelease{}, err
	}
	query := endpoint.Query()
	switch channel {
	case "stable":
		query.Add("channel", "stable")
	case "releaseCandidate":
		query.Add("channel", "rc")
	}
	endpoint.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return ports.WorkerLatestRelease{}, err
	}
	response, err := s.client.Do(request)
	if err != nil {
		return ports.WorkerLatestRelease{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return ports.WorkerLatestRelease{}, err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return ports.WorkerLatestRelease{}, fmt.Errorf("Version check request failed with status %d: %s", response.StatusCode, body)
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return ports.WorkerLatestRelease{}, err
	}
	if value == nil {
		return ports.WorkerLatestRelease{Null: true}, nil
	}
	// 原 JS 可从数组/基本值解构缺失属性，但 null 在写入前失败，不能提前合并为同一种 JSON 错误。
	if _, ok := value.(map[string]any); !ok {
		return ports.WorkerLatestRelease{}, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return ports.WorkerLatestRelease{}, err
	}
	return ports.WorkerLatestRelease{Version: raw["version"], PublishedAt: raw["published_at"]}, nil
}
