package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ReadMaintenance 随 ctx 读取原状态，缺失等同非维护；损坏记录不静默降级为正常写服务。
func (s *IdentityStore) ReadMaintenance(ctx context.Context) (domain.MaintenanceState, error) {
	raw, e := s.ServerMetadata(ctx, "maintenance-mode")
	var state domain.MaintenanceState
	if e != nil || raw == nil {
		return state, e
	}
	e = json.Unmarshal(raw, &state)
	return state, e
}

// SaveMaintenance 在 ctx 下原子覆盖维护键 state，不接收其他元数据键或记录 secret 日志。
func (s *IdentityStore) SaveMaintenance(ctx context.Context, state domain.MaintenanceState) error {
	raw, e := json.Marshal(state)
	if e != nil {
		return e
	}
	return s.queries.SaveMaintenance(ctx, raw)
}
