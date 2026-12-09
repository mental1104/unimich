package postgres

import (
	"context"
	"encoding/json"
)

// UpsertFutoCloudBackend 在 ctx 下保存 configuration 的原固定云行，不更改主密钥或其他后端。
func (s *IdentityStore) UpsertFutoCloudBackend(ctx context.Context, configuration json.RawMessage) error {
	return s.queries.UpsertFutoCloudBackend(ctx, configuration)
}

// FutoSessionSecret 在 ctx 下读取原安装 session-secret，缺失/查询错误由认证用例保留为验证失败。
func (s *IdentityStore) FutoSessionSecret(ctx context.Context) (json.RawMessage, error) {
	return s.queries.ReadFutoSessionSecret(ctx)
}
