package ports

import (
	"context"
	"encoding/json"
)

// LicenseStore 仅允许读写原系统许可键；用户许可通过 IdentityStore 已有 metadata 方法保存。
type LicenseStore interface {
	// ServerMetadata 返回 key 对应原 JSON；缺失返回 nil，ctx 取消传播到数据库。
	ServerMetadata(ctx context.Context, key string) (json.RawMessage, error)
	// SaveServerLicense 替换固定 license 键；value 为已经完成签名验证的 JSON，不影响其他配置。
	SaveServerLicense(ctx context.Context, value json.RawMessage) error
	// DeleteServerLicense 幂等删除固定 license 键，不影响用户许可。
	DeleteServerLicense(ctx context.Context) error
}

// LicenseVerifier 只验证上游签名；实现不能绕过密码学验证或接受客户端提供的公钥。
type LicenseVerifier interface {
	// Verify 对 key 和 activation 执行签名验证；serverOnly 限定服务端公钥，返回是否匹配。
	Verify(key, activation string, serverOnly bool) bool
}
