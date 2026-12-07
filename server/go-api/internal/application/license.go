package application

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
	"time"
)

// Licenses 编排原系统和用户许可；不签发激活码，原签名验证成功后才写入固定 metadata 键。
type Licenses struct {
	users    ports.IdentityStore
	server   ports.LicenseStore
	verifier ports.LicenseVerifier
}

// NewLicenses 注入用户存储、系统存储与当前环境验证器，连接生命周期由装配层负责。
func NewLicenses(users ports.IdentityStore, server ports.LicenseStore, verifier ports.LicenseVerifier) *Licenses {
	return &Licenses{users: users, server: server, verifier: verifier}
}

// Get 在 ctx 下读取本人或服务端许可；serverOnly 入口已通过 HTTP admin/scope，原用户 null 值保留 500 行为。
func (s *Licenses) Get(ctx context.Context, actor domain.Actor, serverOnly bool) (json.RawMessage, error) {
	if serverOnly {
		raw, e := s.server.ServerMetadata(ctx, "license")
		if e != nil {
			return nil, e
		}
		if !domain.JSONTruthy(raw) {
			return nil, fault(domain.Missing, "Not Found")
		}
		return raw, nil
	}
	rows, e := s.users.UserMetadata(ctx, actor.User.ID)
	if e != nil {
		return nil, e
	}
	for _, row := range rows {
		if row.Key == "license" {
			if string(row.Value) == "null" {
				return nil, fault(domain.Internal, "Failed to get user license")
			}
			return domain.NormalizeUserLicense(row.Value), nil
		}
	}
	return nil, fault(domain.Missing, "Not Found")
}

// Set 验证 input 的原前缀及签名后保存当前 UTC 激活时间；ctx 取消或数据库失败不返回成功。
// serverOnly 限定服务端许可，用户许可接受原客户端或服务端签名；actor 提供本人存储边界。
func (s *Licenses) Set(ctx context.Context, actor domain.Actor, serverOnly bool, input domain.LicenseInput) (json.RawMessage, error) {
	prefixOK := strings.HasPrefix(input.LicenseKey, "IMSV-") || !serverOnly && strings.HasPrefix(input.LicenseKey, "IMCL-")
	if !prefixOK || !s.verifier.Verify(input.LicenseKey, input.ActivationKey, serverOnly) {
		return nil, fault(domain.Invalid, "Invalid license key")
	}
	value := struct {
		domain.LicenseInput
		ActivatedAt string `json:"activatedAt"`
	}{input, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	raw, e := json.Marshal(value)
	if e != nil {
		return nil, e
	}
	if serverOnly {
		e = s.server.SaveServerLicense(ctx, raw)
	} else {
		e = s.users.PutMetadata(ctx, actor.User.ID, "license", raw)
	}
	return raw, e
}

// Delete 幂等删除原固定键；serverOnly 不影响任何用户许可，用户删除只作用于 actor 本人。
func (s *Licenses) Delete(ctx context.Context, actor domain.Actor, serverOnly bool) error {
	if serverOnly {
		return s.server.DeleteServerLicense(ctx)
	}
	return s.users.DeleteMetadata(ctx, actor.User.ID, "license")
}
