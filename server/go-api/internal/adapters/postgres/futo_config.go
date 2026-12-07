package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoBandwidth 在 ctx 下只读取原 throttle 键，缺失由应用使用不限速默认值。
func (s *IdentityStore) FutoBandwidth(ctx context.Context) (*domain.FutoBandwidth, error) {
	data, e := s.queries.ReadFutoThrottle(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var value domain.FutoBandwidth
	e = json.Unmarshal(data, &value)
	return &value, e
}

// SetFutoBandwidth 在 ctx 下替换原 throttle JSON；不写入其他安装配置。
func (s *IdentityStore) SetFutoBandwidth(ctx context.Context, value domain.FutoBandwidth) error {
	data, e := json.Marshal(value)
	if e != nil {
		return e
	}
	return s.queries.WriteFutoThrottle(ctx, data)
}

// FutoConnectionsOverride 读取原连接数设置；原代码以零值视作缺失，保留该兼容规则。
func (s *IdentityStore) FutoConnectionsOverride(ctx context.Context) (*int, error) {
	data, e := s.queries.ReadFutoConnectionsOverride(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var value struct {
		Connections int `json:"connections"`
	}
	if e = json.Unmarshal(data, &value); e != nil {
		return nil, e
	}
	if value.Connections == 0 {
		return nil, nil
	}
	return &value.Connections, nil
}

// SetFutoConnectionsOverride 写原键，nil 精确删除 override；两次更新不合并成与原版不同的事务。
func (s *IdentityStore) SetFutoConnectionsOverride(ctx context.Context, value *int) error {
	if value == nil {
		return s.queries.DeleteFutoConnectionsOverride(ctx)
	}
	data, e := json.Marshal(struct {
		Connections int `json:"connections"`
	}{*value})
	if e != nil {
		return e
	}
	return s.queries.WriteFutoConnectionsOverride(ctx, data)
}

// FutoPlacements 返回原无 ORDER BY 仓库顺序，应用依原 Map 的首见顺序去重。
func (s *IdentityStore) FutoPlacements(ctx context.Context) ([]domain.FutoPlacement, error) {
	rows, e := s.queries.ListFutoRepositoryPlacements(ctx)
	out := make([]domain.FutoPlacement, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.FutoPlacement{SiteCode: r.SiteCode, StorageClusterCode: r.StorageClusterCode})
	}
	return out, e
}
