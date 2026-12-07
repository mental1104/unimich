package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// SaveServerLicense 在 ctx 下只保存原系统 license 键，value 已通过应用层签名校验。
func (s *IdentityStore) SaveServerLicense(ctx context.Context, value json.RawMessage) error {
	return s.queries.SaveServerLicense(ctx, value)
}

// DeleteServerLicense 在 ctx 下幂等删除原系统许可，用户 metadata 保持独立。
func (s *IdentityStore) DeleteServerLicense(ctx context.Context) error {
	return s.queries.DeleteServerLicense(ctx)
}

// licensedUser 为成功查询的 row 附上原用户许可，queryError 原样传播，避免无行时读取错误用户元数据。
// 仅身份管理资料查询使用此方法；公开用户简表仍使用不带私有许可的 userModel。
func (s *IdentityStore) licensedUser(ctx context.Context, row sqlcgen.User, queryError error) (domain.User, error) {
	if queryError != nil {
		return domain.User{}, databaseError(queryError)
	}
	user := userModel(row)
	rows, e := s.UserMetadata(ctx, user.ID)
	if e != nil {
		return domain.User{}, e
	}
	for _, item := range rows {
		if item.Key == "license" && domain.JSONTruthy(item.Value) {
			user.License = domain.NormalizeUserLicense(item.Value)
			break
		}
	}
	return user, nil
}
