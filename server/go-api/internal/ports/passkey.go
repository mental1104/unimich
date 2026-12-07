package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// PasskeyStore 仅管理原有凭据，不因 API 迁移解除原版强制禁用注册/认证的门禁。
type PasskeyStore interface {
	// Passkeys 在 ctx 下限定 owner，id 可选，按原创建时间倒序返回管理资料。
	Passkeys(ctx context.Context, owner string, id *string) ([]domain.Passkey, error)
	// Passkey 读取 id 的 owner/管理字段，无行返回 ErrNotFound，应用必须检查 owner。
	Passkey(ctx context.Context, id string) (domain.Passkey, error)
	// RenamePasskey 在 ctx 下更新已授权 id 的 nullable name，不修改认证器材料。
	RenamePasskey(ctx context.Context, id string, name *string) (domain.Passkey, error)
	// DeletePasskey 删除已授权 id，不撤销由该凭据建立的既有会话。
	DeletePasskey(ctx context.Context, id string) error
}
