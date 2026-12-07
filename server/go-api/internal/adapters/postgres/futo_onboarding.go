package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// HasFutoOnboardingConfig 在 ctx 下按原行存在语义读取确认状态，JSON null 仍返回 true。
func (s *IdentityStore) HasFutoOnboardingConfig(ctx context.Context, key domain.FutoOnboardingKey) (bool, error) {
	return s.queries.HasFutoOnboardingConfig(ctx, sqlcgen.FutoBackupsConfigurationKeyEnum(key))
}

// FutoOnboardingRestoreJob 在 ctx 下读取原活动/最新恢复点，失败终态不能显示为等待继续。
func (s *IdentityStore) FutoOnboardingRestoreJob(ctx context.Context) (string, error) {
	row, e := s.queries.ReadFutoOnboardingRestoreJob(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	switch row.Status {
	case "queued", "running", "complete", "warn":
		return row.ID, nil
	}
	return "", nil
}

// FutoOnboardingConfig 在 ctx 下读取原 key，缺失为 nil，真实 JSON null 不当作缺失。
func (s *IdentityStore) FutoOnboardingConfig(ctx context.Context, key domain.FutoOnboardingKey) (json.RawMessage, error) {
	value, e := s.queries.ReadFutoOnboardingConfig(ctx, sqlcgen.FutoBackupsConfigurationKeyEnum(key))
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	return value, e
}

// SetFutoOnboardingConfig 在 ctx 下覆盖一个原配置键；value 只在 SQL 参数中传递，不输出秘密。
func (s *IdentityStore) SetFutoOnboardingConfig(ctx context.Context, key domain.FutoOnboardingKey, value json.RawMessage) error {
	return s.queries.WriteFutoOnboardingConfig(ctx, sqlcgen.WriteFutoOnboardingConfigParams{ConfigKey: sqlcgen.FutoBackupsConfigurationKeyEnum(key), ConfigValue: value})
}

// DeleteFutoOnboardingConfig 在 ctx 下精确删除 key，保留原读取后删除的独立操作顺序。
func (s *IdentityStore) DeleteFutoOnboardingConfig(ctx context.Context, key domain.FutoOnboardingKey) error {
	return s.queries.DeleteFutoOnboardingConfig(ctx, sqlcgen.FutoBackupsConfigurationKeyEnum(key))
}
