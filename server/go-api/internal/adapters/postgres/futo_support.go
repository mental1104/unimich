package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ConsumeFutoSupportRun 在 ctx 下锁定原配置行并事务扣减；返回扣减前设置，缺失或剩余零不写入。
// 保留配置中的额外属性；无法解释的历史字段返回错误，由支持模式按原 begin catch 降级，不能阻断主任务。
func (s *IdentityStore) ConsumeFutoSupportRun(ctx context.Context) (*domain.FutoSupportSettings, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	q := s.queries.WithTx(tx)
	raw, e := q.LockFutoSupportSettings(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var settings domain.FutoSupportSettings
	if e = json.Unmarshal(raw, &settings); e != nil {
		return nil, e
	}
	if settings.RemainingRuns <= 0 {
		return nil, nil
	}
	var object map[string]json.RawMessage
	if e = json.Unmarshal(raw, &object); e != nil {
		return nil, e
	}
	object["remainingRuns"], _ = json.Marshal(settings.RemainingRuns - 1)
	value, e := domain.FutoJSON(object)
	if e != nil {
		return nil, e
	}
	if e = q.WriteFutoOnboardingConfig(ctx, sqlcgen.WriteFutoOnboardingConfigParams{ConfigKey: "support-mode", ConfigValue: value}); e != nil {
		return nil, e
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, e
	}
	return &settings, nil
}
