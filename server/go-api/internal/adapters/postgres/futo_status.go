package postgres

import (
	"bytes"
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// futoOptionalDate 保留原 Date?.toISOString：缺失省略，有值统一为毫秒 UTC。
func futoOptionalDate(value *time.Time) *string {
	if value == nil {
		return nil
	}
	text := value.UTC().Format("2006-01-02T15:04:05.000Z")
	return &text
}

// FutoScheduleStatus 在 ctx 下读取原计划和原 array_position 顺序，不创建/启动计划。
func (s *IdentityStore) FutoScheduleStatus(ctx context.Context, id string) (*domain.FutoScheduleStatus, error) {
	r, e := s.queries.ReadFutoStatusSchedule(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &domain.FutoScheduleStatus{ID: r.ID, Name: r.Name, Paused: r.Paused, Cron: r.Cron, LastRun: futoOptionalDate(r.LastRun), LastFinished: futoOptionalDate(r.LastFinished), Repositories: r.Repositories}, nil
}

// FutoBackupJobStatus 在 ctx 下先查 queued/running 的最小 sequence，没有时按时间/sequence 取最近历史。
// 不运行任务，不输出 data、日志路径、sequence 或原 DTO 未提供的运行进度。
func (s *IdentityStore) FutoBackupJobStatus(ctx context.Context, id string) (*domain.FutoJobStatus, error) {
	r, e := s.queries.ReadFutoActiveBackupJob(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		r, e = s.queries.ReadFutoLatestBackupJob(ctx, id)
	}
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	outcome := r.Outcome
	if bytes.Equal(bytes.TrimSpace(outcome), []byte("null")) {
		outcome = nil
	}
	return &domain.FutoJobStatus{ID: r.ID, Name: string(r.Name), RepositoryID: r.RepositoryId, Status: string(r.Status), QueuedAt: r.QueuedAt.UTC().Format("2006-01-02T15:04:05.000Z"), Start: futoOptionalDate(r.Start), End: futoOptionalDate(r.End), Outcome: outcome}, nil
}

// FutoDumpWarningIgnored 在 ctx 下按原 key 存在性读取，即使 isIgnored:false 也为 true。
func (s *IdentityStore) FutoDumpWarningIgnored(ctx context.Context) (bool, error) {
	return s.queries.HasFutoDumpWarning(ctx)
}
