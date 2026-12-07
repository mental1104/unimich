package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// FutoImmichIntegration 在 ctx 下读取原无排序首行；不借读取操作修复或创建配置。
func (s *IdentityStore) FutoImmichIntegration(ctx context.Context) (*domain.FutoImmichIntegration, error) {
	r, e := s.queries.ReadFutoImmichIntegration(ctx)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &domain.FutoImmichIntegration{ID: r.RepositoryId, ScheduleID: r.ScheduleId, Configuration: r.Configuration}, nil
}

// IgnoreFutoDatabaseDumpWarning 在 ctx 下替换原键；不发送原实现没有的事件或遥测。
func (s *IdentityStore) IgnoreFutoDatabaseDumpWarning(ctx context.Context) error {
	return s.queries.IgnoreFutoDatabaseDumpWarning(ctx)
}

// SaveFutoImmichIntegration 在 ctx 下按原事务删除其他集成，再覆盖当前配置；先前仓库/计划写入不并入事务。
func (s *IdentityStore) SaveFutoImmichIntegration(ctx context.Context, value domain.FutoImmichIntegration) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	if e = q.DeleteOtherFutoImmichIntegrations(ctx, value.ID); e != nil {
		return e
	}
	if e = q.SaveFutoImmichIntegration(ctx, sqlcgen.SaveFutoImmichIntegrationParams{RepositoryId: value.ID, ScheduleId: value.ScheduleID, Configuration: value.Configuration}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
