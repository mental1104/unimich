package machinelearning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// TextEncoder 是原 multipart CLIP 协议的 Go 适配器；拥有健康检查协程，借用 HTTP client 和父 context。
// lifecycle 串行配置/关闭，mu 仅保护配置和可用性快照；预测期间不持锁等待网络。
type TextEncoder struct {
	parent             context.Context
	client             *http.Client
	lifecycle          sync.Mutex
	mu                 sync.RWMutex
	configured, closed bool
	settings           domain.MachineLearningEndpoints
	healthy            map[string]bool
	cancel             context.CancelFunc
	done               chan struct{}
}

// NewTextEncoder 借用 parent/client，未 Configure 前拒绝编码；client=nil 使用原默认传输。
// 调用方必须 Close，以取消并等待所有健康检查，但不关闭借用的 client。
func NewTextEncoder(parent context.Context, client *http.Client) *TextEncoder {
	if client == nil {
		client = http.DefaultClient
	}
	return &TextEncoder{parent: parent, client: client, healthy: map[string]bool{}}
}

// Configure 替换 settings 并保留仍存在端点的可用性；停止上一代检查后再启动新一代。
// 不发预测请求，disabled 或关闭 availability 时不巡检；配置切片复制，不持有调用方可变数组。
func (s *TextEncoder) Configure(settings domain.MachineLearningEndpoints) error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return errors.New("machine learning encoder is closed")
	}
	s.stopChecks()
	settings.URLs = append([]string{}, settings.URLs...)
	s.mu.Lock()
	s.settings = settings
	s.configured = true
	for old := range s.healthy {
		keep := false
		for _, u := range settings.URLs {
			keep = keep || old == u
		}
		if !keep {
			delete(s.healthy, old)
		}
	}
	s.mu.Unlock()
	if !settings.Enabled || !settings.AvailabilityEnabled {
		return nil
	}
	ctx, cancel := context.WithCancel(s.parent)
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	// 轮询与原 setInterval 一样允许不同轮次检查重叠；关闭先停止产生任务，再等待在途请求退出。
	go func() {
		defer close(done)
		var work sync.WaitGroup
		tick := func() {
			for _, endpoint := range settings.URLs {
				work.Add(1)
				go func() { defer work.Done(); s.check(ctx, endpoint, settings.Timeout) }()
			}
		}
		interval := settings.Interval
		if interval < time.Millisecond {
			interval = time.Millisecond
		}
		timer := time.NewTicker(interval)
		defer timer.Stop()
		tick()
		for {
			select {
			case <-ctx.Done():
				work.Wait()
				return
			case <-timer.C:
				tick()
			}
		}
	}()
	return nil
}

// stopChecks 只由持有 lifecycle 的 Configure/Close 调用，取消后等待原检查句柄，不重启超时任务。
func (s *TextEncoder) stopChecks() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
		s.cancel = nil
		s.done = nil
	}
}

// Close 停止受理新编码并等待本适配器的健康请求退出，不关闭共享连接池。
func (s *TextEncoder) Close() {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.stopChecks()
}

// endpointURL 按 new URL(path, endpoint) 的相对路径规则解析，只允许模型 HTTP/HTTPS，不发送 URL 内嵌凭据。
func endpointURL(endpoint, path string) (string, error) {
	base, e := url.Parse(endpoint)
	if e != nil || base == nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil {
		return "", errors.New("invalid machine learning URL")
	}
	return base.ResolveReference(&url.URL{Path: path}).String(), nil
}

// setHealthy 保存 endpoint 的实际结果；URL 只用于状态索引，不把查询、模型输入或响应正文写入日志。
func (s *TextEncoder) setHealthy(endpoint string, healthy bool) {
	s.mu.Lock()
	s.healthy[endpoint] = healthy
	s.mu.Unlock()
}

// check 在 parent 下对 endpoint 发原 GET ping；timeout 单独限制请求，取消配置时不把取消当端点不健康。
func (s *TextEncoder) check(parent context.Context, endpoint string, timeout time.Duration) {
	if timeout < 0 {
		// 原 AbortSignal.timeout 对非法负值直接抛错，在 catch 中标记失败，不发出 ping。
		if parent.Err() == nil {
			s.setHealthy(endpoint, false)
		}
		return
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	target, e := endpointURL(endpoint, "ping")
	healthy := false
	if e == nil {
		var request *http.Request
		request, e = http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if e == nil {
			var response *http.Response
			response, e = s.client.Do(request)
			if e == nil {
				healthy = response.StatusCode >= 200 && response.StatusCode < 300
				_ = response.Body.Close()
			}
		}
	}
	if parent.Err() == nil {
		s.setHealthy(endpoint, healthy)
	}
}

// textForm 将 request 转为原 entries/text 两个字段；Language=nil 省略 options.language，空字符串不省略。
// 文本字段按原 FormData 将 CR/LF 规范化为 CRLF，缓存仍使用原查询；返回各故障转移端点可重放的负载。
func textForm(request domain.TextEncodingRequest) ([]byte, string, error) {
	type options struct {
		Language *string `json:"language,omitempty"`
	}
	type model struct {
		ModelName string  `json:"modelName"`
		Options   options `json:"options"`
	}
	type clip struct {
		Textual model `json:"textual"`
	}
	payload := struct {
		Clip clip `json:"clip"`
	}{clip{model{request.ModelName, options{request.Language}}}}
	entries, e := domain.FutoJSON(payload)
	if e != nil {
		return nil, "", e
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if e = writer.WriteField("entries", string(entries)); e != nil {
		return nil, "", e
	}
	if e = writer.WriteField("text", strings.ReplaceAll(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(request.Query), "\n", "\r\n")); e != nil {
		return nil, "", e
	}
	if e = writer.Close(); e != nil {
		return nil, "", e
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

// EncodeText 在 ctx 下先访问健康端点再访问其他端点，保留组内配置顺序与重复 URL。
// 单端点预测最长两分钟；HTTP/截断/JSON 失败继续下一个，成功 JSON 的 clip 形状错误不另换端点。
func (s *TextEncoder) EncodeText(ctx context.Context, request domain.TextEncodingRequest) (string, error) {
	body, contentType, e := textForm(request)
	if e != nil {
		return "", e
	}
	s.mu.RLock()
	if !s.configured || s.closed {
		closed := s.closed
		s.mu.RUnlock()
		if closed {
			return "", errors.New("machine learning encoder is closed")
		}
		return "", errors.New("Machine learning repository not been setup")
	}
	order := make([]string, 0, len(s.settings.URLs))
	for _, healthy := range []bool{true, false} {
		for _, endpoint := range s.settings.URLs {
			known := !s.settings.AvailabilityEnabled || s.healthy[endpoint]
			if known == healthy {
				order = append(order, endpoint)
			}
		}
	}
	s.mu.RUnlock()
	for index, endpoint := range order {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		raw, err := s.predict(ctx, endpoint, body, contentType)
		if err != nil {
			s.setHealthy(endpoint, false)
			slog.Warn("Machine learning request failed", "endpointIndex", index)
			continue
		}
		// 原 predict 在 JSON 成功后即标记健康，encodeText 才读取 clip；缺失/错误 clip 不触发第二次预测。
		s.setHealthy(endpoint, true)
		var response struct {
			Clip *string `json:"clip"`
		}
		if json.Unmarshal(raw, &response) != nil || response.Clip == nil {
			return "", errors.New("invalid machine learning clip response")
		}
		return *response.Clip, nil
	}
	return "", errors.New("machine learning request failed for all URLs")
}

// predict 对一个 endpoint 发完整表单；ctx 取消或两分钟截止同时作用于响应正文读取，连接由此关闭。
func (s *TextEncoder) predict(parent context.Context, endpoint string, body []byte, contentType string) (json.RawMessage, error) {
	target, e := endpointURL(endpoint, "predict")
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	request.Header.Set("Content-Type", contentType)
	response, e := s.client.Do(request)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("machine learning status %d", response.StatusCode)
	}
	raw, e := io.ReadAll(response.Body)
	if e != nil {
		return nil, e
	}
	if !json.Valid(raw) {
		return nil, errors.New("invalid machine learning JSON response")
	}
	return raw, nil
}
