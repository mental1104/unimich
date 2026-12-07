package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Passkeys 在 ctx 下限定 owner/id 并按原创建时间倒序，只查询原公开管理字段，空列表不返回 null。
func (s *IdentityStore) Passkeys(ctx context.Context, owner string, id *string) ([]domain.Passkey, error) {
	rows, e := s.queries.ListPasskeys(ctx, sqlcgen.ListPasskeysParams{OwnerID: owner, ID: id})
	out := make([]domain.Passkey, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.Passkey{ID: row.ID, UserID: row.UserId, Name: row.Name, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, UsedAt: row.UsedAt})
	}
	return out, e
}

// Passkey 在 ctx 下读取 id 的 owner/管理字段，缺失映射统一无行错误；应用不允许管理员绕过 owner。
func (s *IdentityStore) Passkey(ctx context.Context, id string) (domain.Passkey, error) {
	row, e := s.queries.ReadPasskey(ctx, id)
	return domain.Passkey{ID: row.ID, UserID: row.UserId, Name: row.Name, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, UsedAt: row.UsedAt}, databaseError(e)
}

// RenamePasskey 在 ctx 下更新已授权 id 的 nullable name，使用原数据库触发器维护 updatedAt。
func (s *IdentityStore) RenamePasskey(ctx context.Context, id string, name *string) (domain.Passkey, error) {
	row, e := s.queries.RenamePasskey(ctx, sqlcgen.RenamePasskeyParams{ID: id, Name: name})
	return domain.Passkey{ID: row.ID, UserID: row.UserId, Name: row.Name, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, UsedAt: row.UsedAt}, databaseError(e)
}

// DeletePasskey 在 ctx 下删除已授权凭据，数据库约束和已存在会话均保留原行为。
func (s *IdentityStore) DeletePasskey(ctx context.Context, id string) error {
	return s.queries.DeletePasskey(ctx, id)
}
