package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// FutoAuth 保留 Immich 装配的云连接、独立会话校验和仓库操作票据；requireSession 在此装配中为 false。
type FutoAuth struct {
	store            ports.FutoAuthStore
	provider         ports.FutoAuthProvider
	settings         ports.EmailPolicy
	events           ports.FutoAuthEvents
	telemetry        ports.FutoOnboardingTelemetry
	sessions         ports.FutoSessionVerifier
	fixedExternalURL string
}

// NewFutoAuth 注入原存储/提供方/当前外部地址/公开事件/遥测/会话验证器，构造时不联网或创建身份。
func NewFutoAuth(store ports.FutoAuthStore, provider ports.FutoAuthProvider, settings ports.EmailPolicy, events ports.FutoAuthEvents, telemetry ports.FutoOnboardingTelemetry, sessions ports.FutoSessionVerifier) *FutoAuth {
	return &FutoAuth{store: store, provider: provider, settings: settings, events: events, telemetry: telemetry, sessions: sessions}
}

// authFailure 构造仅含原 message/reason 的 HTTP 失败，不携带底层错误。
func authFailure(status int, message, reason string) error {
	return &domain.FutoAuthFailure{Status: status, Message: message, Reason: reason}
}

// futoAuthFields 模拟读取远端 JSON 对象属性；null 会抛错，其余原始类型的缺失属性按 undefined 处理。
func futoAuthFields(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || len(raw) == 0 {
		return nil, errors.New("backup provider response is null")
	}
	fields := map[string]json.RawMessage{}
	if e := json.Unmarshal(raw, &fields); e != nil {
		return map[string]json.RawMessage{}, nil
	}
	return fields, nil
}

// futoAuthPollFailure 返回原失败状态；提供方具体原因统一映射，避免泄漏远端令牌。
func futoAuthPollFailure(reason string) json.RawMessage {
	raw, _ := domain.FutoJSON(struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}{"FAILURE", reason})
	return raw
}

// cloud 在 ctx 下读取原默认后端，非 yucca 类型当作未连接；空/损坏配置保留原读取失败。
func (s *FutoAuth) cloud(ctx context.Context) (*domain.FutoCloudIdentity, error) {
	row, e := s.store.FutoBackend(ctx, domain.FutoCloudBackendID)
	if e != nil || row == nil {
		return nil, e
	}
	fields, e := futoAuthFields(row.Configuration)
	if e != nil {
		return nil, e
	}
	if string(fields["type"]) != `"yucca"` {
		return nil, nil
	}
	return &domain.FutoCloudIdentity{Raw: row.Configuration, AccessToken: fields["accessToken"], UserID: fields["userId"]}, nil
}

// Authorize 在 ctx 下启动 connect 或 identity 登录；identity 未连接时保留原明确 400，而非访问远端。
func (s *FutoAuth) Authorize(ctx context.Context, identity bool) (json.RawMessage, error) {
	if identity {
		cloud, e := s.cloud(ctx)
		if e != nil {
			return nil, e
		}
		if cloud == nil {
			return nil, authFailure(400, "Connect this instance to a FUTO Backups account before signing in", "NOT_CONNECTED")
		}
	}
	endpoint, e := s.provider.AuthEndpoint(ctx)
	if e == nil {
		var raw json.RawMessage
		raw, e = s.provider.DeviceAuthorize(ctx, endpoint)
		if e == nil {
			return raw, nil
		}
	}
	s.telemetry.RepositoryTelemetry("Device flow authentication errored", map[string]any{"error": map[string]any{}})
	return nil, authFailure(502, "Could not start a FUTO Backups login", "UNKNOWN")
}

// connectionName 读取当前外部 URL 的 host，解析失败才回退本进程主机名；不使用客户端连接名称覆盖。
func (s *FutoAuth) connectionName(ctx context.Context) (string, error) {
	address := s.fixedExternalURL
	if address == "" {
		settings, e := s.settings.EmailSettings(ctx)
		if e != nil {
			return "", e
		}
		address = settings.ExternalDomain
	}
	parsed, e := url.Parse(address)
	if e == nil && parsed.Host != "" {
		host := strings.ToLower(parsed.Hostname())
		port := parsed.Port()
		if number, e := strconv.Atoi(port); e == nil {
			port = strconv.Itoa(number)
		}
		if parsed.Scheme == "https" && port == "443" || parsed.Scheme == "http" && port == "80" || parsed.Scheme == "ftp" && port == "21" {
			port = ""
		}
		if port != "" {
			return net.JoinHostPort(host, port), nil
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return host, nil
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "immich"
	}
	return host, nil
}

// adopt 在 ctx 下按原已保存云仓库的 remoteId 做 best-effort adoption；失败不撤销已连接后端。
func (s *FutoAuth) adopt(ctx context.Context, endpoint string, token json.RawMessage) {
	raw, e := s.provider.CloudIdentity(ctx, endpoint, token)
	if e != nil {
		return
	}
	identity, e := futoAuthFields(raw)
	if e != nil || !domain.JSONTruthy(identity["connectionId"]) {
		return
	}
	rows, e := s.store.FutoRepositories(ctx)
	if e != nil {
		return
	}
	ids := []string{}
	for _, row := range rows {
		if row.BackendID == domain.FutoCloudBackendID {
			ids = append(ids, row.RemoteID)
		}
	}
	if len(ids) == 0 {
		return
	}
	if e = s.provider.AdoptRepositories(ctx, endpoint, token, identity["connectionId"], ids); e == nil {
		s.telemetry.RepositoryTelemetry("Adopted repositories into instance connection", map[string]any{"connectionId": identity["connectionId"], "count": len(ids)})
	}
}

// Poll 在 ctx 下执行四类状态迁移；成功连接先保存再尝试 adoption，再发布不含凭据的原 BackendCreate 事件。
func (s *FutoAuth) Poll(ctx context.Context, code string, identity bool) json.RawMessage {
	var cloud *domain.FutoCloudIdentity
	var e error
	if identity {
		cloud, e = s.cloud(ctx)
		if e != nil {
			return futoAuthPollFailure("UNKNOWN")
		}
		if cloud == nil {
			return futoAuthPollFailure("NOT_CONNECTED")
		}
	}
	endpoint, e := s.provider.AuthEndpoint(ctx)
	if e != nil {
		return futoAuthPollFailure("UNKNOWN")
	}
	name := ""
	if !identity {
		name, e = s.connectionName(ctx)
		if e != nil {
			return futoAuthPollFailure("UNKNOWN")
		}
	}
	raw, e := s.provider.DevicePoll(ctx, endpoint, code, name, identity)
	if e != nil {
		return futoAuthPollFailure("UNKNOWN")
	}
	poll, e := futoAuthFields(raw)
	if e != nil {
		return futoAuthPollFailure("UNKNOWN")
	}
	status := poll["status"]
	var statusText string
	_ = json.Unmarshal(status, &statusText)
	if statusText == "FAILURE" {
		s.telemetry.RepositoryTelemetry("Device flow authentication failed", map[string]any{"reason": poll["reason"]})
		return futoAuthPollFailure("DEVICE_FLOW_FAILED")
	}
	if statusText != "SUCCESS" {
		result, _ := domain.FutoJSON(struct {
			Status json.RawMessage `json:"status,omitempty"`
		}{status})
		return result
	}
	if !domain.JSONTruthy(poll["userId"]) {
		return futoAuthPollFailure("UNKNOWN")
	}
	if identity {
		claimed := cloud.UserID
		if !domain.JSONTruthy(claimed) {
			auth, e := s.provider.CloudIdentity(ctx, endpoint, cloud.AccessToken)
			if e != nil {
				return futoAuthPollFailure("UNKNOWN")
			}
			fields, e := futoAuthFields(auth)
			if e != nil {
				return futoAuthPollFailure("UNKNOWN")
			}
			claimed = fields["id"]
			patch, _ := domain.FutoJSON(struct {
				UserID json.RawMessage `json:"userId,omitempty"`
			}{claimed})
			updated, e := domain.MergeFutoJSON(cloud.Raw, patch)
			if len(claimed) == 0 {
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(cloud.Raw, &fields)
				delete(fields, "userId")
				updated, e = domain.FutoJSON(fields)
			}
			if e != nil {
				return futoAuthPollFailure("UNKNOWN")
			}
			if e = s.store.UpsertFutoCloudBackend(ctx, updated); e != nil {
				return futoAuthPollFailure("UNKNOWN")
			}
		}
		if !futoAuthEqual(claimed, poll["userId"]) {
			return futoAuthPollFailure("WRONG_ACCOUNT")
		}
		return json.RawMessage(`{"status":"SUCCESS"}`)
	}
	if !domain.JSONTruthy(poll["accessToken"]) {
		return futoAuthPollFailure("UNKNOWN")
	}
	configuration, _ := domain.FutoJSON(struct {
		Type        string          `json:"type"`
		AccessToken json.RawMessage `json:"accessToken"`
		UserID      json.RawMessage `json:"userId"`
	}{"yucca", poll["accessToken"], poll["userId"]})
	if e = s.store.UpsertFutoCloudBackend(ctx, configuration); e != nil {
		return futoAuthPollFailure("UNKNOWN")
	}
	s.adopt(ctx, endpoint, poll["accessToken"])
	s.telemetry.RepositoryTelemetry("Connected FUTO Backups backend", map[string]any{"backendId": domain.FutoCloudBackendID})
	if e = s.events.CloudBackendConnected(ctx); e != nil {
		return futoAuthPollFailure("UNKNOWN")
	}
	return json.RawMessage(`{"status":"SUCCESS","backendId":"d0368cdd-39ae-40e1-91d6-d81815c65c7e"}`)
}

// futoAuthEqual 保留 JS strict equality 的原始值比较，对来自两份 JSON 的对象/数组不做结构相等替代。
func futoAuthEqual(left, right json.RawMessage) bool {
	var a, b any
	if json.Unmarshal(left, &a) != nil || json.Unmarshal(right, &b) != nil {
		return false
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	default:
		return false
	}
}

// Authenticate 在 ctx 下按原已连接用户和安装密钥验证 token，不要求独立 session guard 在 Immich 模式启用。
func (s *FutoAuth) Authenticate(ctx context.Context, token string) error {
	cloud, e := s.cloud(ctx)
	if e != nil {
		return e
	}
	denied := authFailure(401, "Session token is invalid or expired", "")
	if cloud == nil || token == "" || !domain.JSONTruthy(cloud.UserID) {
		return denied
	}
	secret, e := s.store.FutoSessionSecret(ctx)
	if e != nil || !s.sessions.Verify(ctx, token, secret, cloud.UserID) {
		return denied
	}
	return nil
}

// Ticket 在 ctx 下先查本地仓库/后端，再用 remoteId 请求操作票据；原远端 404 映射 410。
func (s *FutoAuth) Ticket(ctx context.Context, input domain.FutoTicketInput) (json.RawMessage, error) {
	row, e := s.store.FutoRepository(ctx, input.RepositoryID)
	if e != nil {
		return nil, e
	}
	if row == nil {
		return nil, authFailure(404, "Repository not found locally", "")
	}
	backend, e := s.store.FutoBackend(ctx, row.BackendID)
	if e != nil {
		return nil, e
	}
	if backend == nil {
		return nil, authFailure(404, "Backend not found locally", "")
	}
	var cfg domain.FutoBackendConfiguration
	if e = json.Unmarshal(backend.Configuration, &cfg); e != nil {
		return nil, e
	}
	raw, e := s.provider.AuthTicket(ctx, cfg, input.Action, row.RemoteID)
	var remote *domain.FutoProviderFailure
	if errors.As(e, &remote) && remote.Status == 404 {
		return nil, authFailure(410, "Repository not found remotely", "")
	}
	return raw, e
}

// UseFixedExternalURL 在维护模块启动前固定原外部地址；维护模式没有正常 ConfigInit 回调。
func (s *FutoAuth) UseFixedExternalURL(address string) { s.fixedExternalURL = address }
