package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoBackends 在 ctx 下按原无 ORDER BY 查询返回真实后端，配置仅留在内部用例。
func (s *IdentityStore) FutoBackends(ctx context.Context) ([]domain.FutoBackendRecord, error) {
	rows, e := s.queries.ListFutoBackends(ctx)
	out := make([]domain.FutoBackendRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.FutoBackendRecord{ID: r.ID, Configuration: r.Configuration})
	}
	return out, e
}

// CreateFutoLocalBackend 原样保存 path，不访问文件系统；数据库生成原 v4 UUID 并返回提交后的配置。
func (s *IdentityStore) CreateFutoLocalBackend(ctx context.Context, path string) (domain.FutoBackendRecord, error) {
	r, e := s.queries.CreateFutoLocalBackend(ctx, path)
	return domain.FutoBackendRecord{ID: r.ID, Configuration: r.Configuration}, e
}

// FutoTelemetryBackend 只在原 telemetry 键存在时读取固定云后端；缺失表示无出站遥测。
func (s *IdentityStore) FutoTelemetryBackend(ctx context.Context) (json.RawMessage, error) {
	value, e := s.queries.ReadFutoTelemetryBackend(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	return value, e
}

// FutoForcedTelemetryBackend 在 ctx 下读取原固定云后端；只有主动错误上报走此入口，不改变普通遥测门禁。
func (s *IdentityStore) FutoForcedTelemetryBackend(ctx context.Context) (json.RawMessage, error) {
	value, e := s.queries.ReadFutoForcedTelemetryBackend(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	return value, e
}
