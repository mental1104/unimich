package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoSchedules 在 ctx 下投影实际计划，不排序计划行；空集合始终编码为 []。
func (s *IdentityStore) FutoSchedules(ctx context.Context) ([]domain.FutoScheduleStatus, error) {
	rows, e := s.queries.ListFutoSchedules(ctx)
	if e != nil {
		return nil, e
	}
	out := make([]domain.FutoScheduleStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.FutoScheduleStatus{ID: r.ID, Name: r.Name, Paused: r.Paused, Cron: r.Cron, LastRun: futoOptionalDate(r.LastRun), LastFinished: futoOptionalDate(r.LastFinished), Repositories: r.Repositories})
	}
	return out, nil
}

// FutoScheduleIdentity 在 ctx 下遵循原 getInstallationId 的插入后读取，不覆盖已存在的安装 ID 或其他配置。
func (s *IdentityStore) FutoScheduleIdentity(ctx context.Context) (json.RawMessage, error) {
	if e := s.queries.EnsureFutoScheduleIdentity(ctx, domain.NewFutoUUID()); e != nil {
		return nil, e
	}
	return s.queries.ReadFutoScheduleIdentity(ctx)
}
