package futoconnections

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// DefaultURL 保留原 FUTO 公开发现地址，不携带安装或用户数据。
const DefaultURL = "https://meta.futo.cloud/.well-known/yucca.json"

// topologyConfig 是原严格配置对象；两个可选键在声明中不区分继承层，按 global/site/cluster 覆盖。
type topologyConfig struct {
	Math *string `json:"connections_math"`
	Pack *int    `json:"restic_pack_size_mib"`
}

// topologyCluster 对应发现文档中的一个集群，所有字段必需。
type topologyCluster struct {
	Code   string         `json:"code"`
	Name   string         `json:"display_name"`
	Config topologyConfig `json:"cluster_config"`
}

// topologySite 对应发现文档中的站点与默认集群，REST URL 不用于本配置端点发送任何私人资料。
type topologySite struct {
	Code        string            `json:"code"`
	Name        string            `json:"display_name"`
	Description string            `json:"description"`
	URL         string            `json:"rest_url"`
	Default     string            `json:"default_cluster"`
	Config      topologyConfig    `json:"site_config"`
	Clusters    []topologyCluster `json:"clusters"`
}

// topology 是严格验证后的完整公开文档；缓存只在成功解析并检查引用后替换。
type topology struct {
	Root    string         `json:"api_root"`
	Config  topologyConfig `json:"config"`
	Default string         `json:"default_site"`
	Sites   []topologySite `json:"sites"`
}

// Resolver 保留原五分钟成功缓存、一分钟失败缓存和失败时旧值回退；不关闭 TLS 验证。
type Resolver struct {
	url                 string
	client              *http.Client
	transport           *http.Transport
	cores               func() int
	now                 func() time.Time
	mu                  sync.Mutex
	data                *topology
	fetchedAt, failedAt time.Time
	failed              bool
}

// New 使用原公开 url；空值采用 DefaultURL，注入参数供隔离协议测试，不新增安装环境开关。
func New(url string) *Resolver {
	return NewWithExtraCA(url, "")
}

// NewWithExtraCA 保留原NODE_EXTRA_CA_CERTS的附加信任规则；无效文件不关闭验证，仍使用系统根。
// url空值保留原公开发现地址；transport由本实例拥有，API结束时调用Close释放空闲连接。
func NewWithExtraCA(url, extraCA string) *Resolver {
	if url == "" {
		url = DefaultURL
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// 统一由本客户端按原fetch规则处理编码，避免Transport提前gzip解码导致叠加编码和宽松尾部语义变化。
	transport.DisableCompression = true
	if extraCA != "" {
		if data, err := os.ReadFile(extraCA); err == nil {
			roots, err := x509.SystemCertPool()
			if err != nil {
				roots = x509.NewCertPool()
			}
			if roots.AppendCertsFromPEM(data) {
				transport.TLSClientConfig = &tls.Config{RootCAs: roots}
			}
		}
	}
	return &Resolver{url: url, client: &http.Client{Timeout: 8 * time.Second, Transport: transport, CheckRedirect: discoveryRedirect}, transport: transport, cores: runtime.NumCPU, now: time.Now}
}

// discoveryRedirect 对每次独立fetch保留原Node的20次跳转上限；via包含首个请求，第21次跳转在发送前拒绝。
// 不给重定向增加凭据或复用另一跳发现的预算，整条跳转链仍受原八秒请求超时约束。
func discoveryRedirect(request *http.Request, via []*http.Request) error {
	if len(via) > 20 {
		return errors.New("discovery redirect limit exceeded")
	}
	discoveryAcceptEncoding(request)
	return nil
}

// Close 释放本实例的HTTP空闲连接，不清空共享系统信任或修改发现缓存；调用方先停止API请求和任务。
func (r *Resolver) Close() { r.transport.CloseIdleConnections() }

// BaseURL 在 ctx 下返回原发现文档的 API 根去除末尾 /api 或 /api/，不携带安装凭据。
func (r *Resolver) BaseURL(ctx context.Context) (string, error) {
	data, e := r.get(ctx)
	if e != nil {
		return "", e
	}
	root := data.Root
	if strings.HasSuffix(root, "/api/") {
		return strings.TrimSuffix(root, "/api/"), nil
	}
	return strings.TrimSuffix(root, "/api"), nil
}

// strictObject 校验 data 的原必需/可选键和对象边界，禁止未知键及显式 null 冒充 optional。
func strictObject(data json.RawMessage, required, optional []string) (map[string]json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, errors.New("invalid discovery object")
	}
	var obj map[string]json.RawMessage
	if e := json.Unmarshal(data, &obj); e != nil {
		return nil, e
	}
	allowed := map[string]bool{}
	for _, k := range required {
		allowed[k] = true
		if _, ok := obj[k]; !ok {
			return nil, errors.New("missing discovery field")
		}
	}
	for _, k := range optional {
		allowed[k] = true
	}
	for k, v := range obj {
		if !allowed[k] || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return nil, errors.New("invalid discovery field")
		}
	}
	return obj, nil
}

// validateConfig 保留原两个可选字段的类型/范围；表达式本身延迟到使用时验证，失败回退 CPU。
func validateConfig(data json.RawMessage) error {
	_, e := strictObject(data, nil, []string{"connections_math", "restic_pack_size_mib"})
	if e != nil {
		return e
	}
	var value topologyConfig
	if e = json.Unmarshal(data, &value); e != nil {
		return e
	}
	if value.Pack != nil && (*value.Pack < 1 || *value.Pack > 128) {
		return errors.New("invalid discovery pack size")
	}
	return nil
}

// validURL 按原 URL schema 接受带 scheme 的绝对 URL；fetch 自行处理不支持的网络协议。
func validURL(text string) bool {
	u, e := url.Parse(text)
	return e == nil && u.Scheme != "" && (u.Host != "" || u.Opaque != "")
}

// parseTopology 校验严格树及默认引用；缺失字段和未知字段均不能生成一个看似可用的配置。
func parseTopology(data []byte) (*topology, error) {
	obj, e := strictObject(data, []string{"api_root", "config", "default_site", "sites"}, nil)
	if e != nil {
		return nil, e
	}
	if e = validateConfig(obj["config"]); e != nil {
		return nil, e
	}
	var value topology
	if e = json.Unmarshal(data, &value); e != nil {
		return nil, e
	}
	if !validURL(value.Root) || value.Default == "" || len(value.Sites) == 0 {
		return nil, errors.New("invalid discovery topology")
	}
	var sites []json.RawMessage
	if e = json.Unmarshal(obj["sites"], &sites); e != nil {
		return nil, e
	}
	defaultSite := false
	for i, data := range sites {
		site := value.Sites[i]
		fields, e := strictObject(data, []string{"code", "display_name", "description", "rest_url", "default_cluster", "site_config", "clusters"}, nil)
		if e != nil {
			return nil, e
		}
		if e = validateConfig(fields["site_config"]); e != nil {
			return nil, e
		}
		if site.Code == "" || site.Name == "" || site.Default == "" || !validURL(site.URL) || len(site.Clusters) == 0 {
			return nil, errors.New("invalid discovery site")
		}
		if site.Code == value.Default {
			defaultSite = true
		}
		var clusters []json.RawMessage
		if e = json.Unmarshal(fields["clusters"], &clusters); e != nil {
			return nil, e
		}
		defaultCluster := false
		for j, data := range clusters {
			cluster := site.Clusters[j]
			fields, e := strictObject(data, []string{"code", "display_name", "cluster_config"}, nil)
			if e != nil {
				return nil, e
			}
			if e = validateConfig(fields["cluster_config"]); e != nil {
				return nil, e
			}
			if cluster.Code == "" || cluster.Name == "" {
				return nil, errors.New("invalid discovery cluster")
			}
			if cluster.Code == site.Default {
				defaultCluster = true
			}
		}
		if !defaultCluster {
			return nil, errors.New("unknown default discovery cluster")
		}
	}
	if !defaultSite {
		return nil, errors.New("unknown default discovery site")
	}
	return &value, nil
}

// fetch 在 ctx 下按原独立八秒超时获取公开 JSON，不附加会话、数据库或 API Key。
func (r *Resolver) fetch(ctx context.Context, url string) ([]byte, error) {
	request, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return nil, e
	}
	discoveryAcceptEncoding(request)
	response, e := r.client.Do(request)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, errors.New("discovery HTTP failure")
	}
	return discoveryResponseBytes(response)
}

// get 只缓存已完整验证的数据；网络失败保留旧成功值，没有旧值时由 Resolve 回退。
func (r *Resolver) get(ctx context.Context) (*topology, error) {
	r.mu.Lock()
	now := r.now()
	recentFailure := r.failed && now.Sub(r.failedAt) < time.Minute
	if r.data != nil && (now.Sub(r.fetchedAt) < 5*time.Minute || recentFailure) {
		data := r.data
		r.mu.Unlock()
		return data, nil
	}
	if r.data == nil && recentFailure {
		r.mu.Unlock()
		return nil, errors.New("recent discovery failure")
	}
	r.mu.Unlock()
	data, e := r.fetch(ctx, r.url)
	var parsed *topology
	if e == nil {
		var pointer map[string]json.RawMessage
		pointer, e = strictObject(data, []string{"meta_url"}, nil)
		if e == nil {
			var target string
			e = json.Unmarshal(pointer["meta_url"], &target)
			if e == nil && !validURL(target) {
				e = errors.New("invalid discovery metadata URL")
			}
			if e == nil {
				data, e = r.fetch(ctx, target)
			}
			if e == nil {
				parsed, e = parseTopology(data)
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e == nil {
		r.data = parsed
		r.fetchedAt = r.now()
		r.failed = false
		return parsed, nil
	}
	r.failed = true
	r.failedAt = r.now()
	if r.data != nil {
		return r.data, nil
	}
	return nil, e
}

// configuration 按原层级合并；空字符串与 nil 同样视为未指定，未知代码要求调用者回退全局。
func configuration(data *topology, p domain.FutoPlacement) (topologyConfig, bool) {
	value := data.Config
	if p.SiteCode == nil || *p.SiteCode == "" {
		return value, p.StorageClusterCode == nil || *p.StorageClusterCode == ""
	}
	for _, site := range data.Sites {
		if site.Code != *p.SiteCode {
			continue
		}
		if site.Config.Math != nil {
			value.Math = site.Config.Math
		}
		if site.Config.Pack != nil {
			value.Pack = site.Config.Pack
		}
		if p.StorageClusterCode == nil || *p.StorageClusterCode == "" {
			return value, true
		}
		for _, cluster := range site.Clusters {
			if cluster.Code == *p.StorageClusterCode {
				if cluster.Config.Math != nil {
					value.Math = cluster.Config.Math
				}
				if cluster.Config.Pack != nil {
					value.Pack = cluster.Config.Pack
				}
				return value, true
			}
		}
		return topologyConfig{}, false
	}
	return topologyConfig{}, false
}

// Resolve 按原未知放置回退全局、其他发现/表达式失败回退 availableParallelism 的策略返回自动值及来源。
func (r *Resolver) Resolve(ctx context.Context, p domain.FutoPlacement) (float64, string) {
	cores := r.cores()
	data, e := r.get(ctx)
	if e != nil {
		return float64(cores), "cores"
	}
	config, found := configuration(data, p)
	if !found {
		config = data.Config
	}
	if config.Math == nil || *config.Math == "" {
		return float64(cores), "cores"
	}
	value, e := evaluate(*config.Math, cores)
	if e != nil {
		return float64(cores), "cores"
	}
	return math.Max(1, math.Floor(value)), "well-known"
}

// PackSize 在ctx下按global/site/cluster继承原pack大小；网络或文档失败使用工具默认值。
// 未知拓扑与原getResticOptions一样失败，不能沿用配置页Resolve的全局回退来运行真实命令。
func (r *Resolver) PackSize(ctx context.Context, p domain.FutoPlacement) (*int, error) {
	data, err := r.get(ctx)
	if err != nil {
		return nil, nil
	}
	config, found := configuration(data, p)
	if !found {
		if p.SiteCode == nil || *p.SiteCode == "" {
			return nil, fmt.Errorf("Cluster '%s' was provided without a site", *p.StorageClusterCode)
		}
		for _, site := range data.Sites {
			if site.Code == *p.SiteCode {
				return nil, fmt.Errorf("Unknown cluster '%s' for site '%s'", *p.StorageClusterCode, *p.SiteCode)
			}
		}
		return nil, fmt.Errorf("Unknown site '%s'", *p.SiteCode)
	}
	if config.Pack == nil {
		return nil, nil
	}
	value := *config.Pack
	return &value, nil
}
