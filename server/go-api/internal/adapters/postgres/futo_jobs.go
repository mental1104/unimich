package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// futoJobRecord 将真实原表行转成公开投影与独立内部记录，null outcome 省略，日期保持毫秒 UTC。
func futoJobRecord(r sqlcgen.FutoBackupsJob) domain.FutoJobRecord {
	outcome := r.Outcome
	if bytes.Equal(bytes.TrimSpace(outcome), []byte("null")) {
		outcome = nil
	}
	return domain.FutoJobRecord{Public: domain.FutoJobStatus{ID: r.ID, Name: string(r.Name), RepositoryID: r.RepositoryId, Status: string(r.Status), QueuedAt: r.QueuedAt.UTC().Format("2006-01-02T15:04:05.000Z"), Start: futoOptionalDate(r.Start), End: futoOptionalDate(r.End), Outcome: outcome}, Data: r.Data, LogPath: r.LogFilePath, Sequence: r.Sequence, QueuedAt: r.QueuedAt, Start: r.Start}
}

// FutoJob 在 ctx 下读取实际任务，缺失返回 nil，内部字段不会通过公开 DTO 自动输出。
func (s *IdentityStore) FutoJob(ctx context.Context, id string) (*domain.FutoJobRecord, error) {
	r, e := s.queries.ReadFutoJob(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	v := futoJobRecord(r)
	return &v, nil
}

// FutoJobs 在 ctx 下按原仓库/时间/序号顺序读取，空集合编码为 []。
func (s *IdentityStore) FutoJobs(ctx context.Context, repository string) ([]domain.FutoJobRecord, error) {
	rows, e := s.queries.ListFutoJobs(ctx, repository)
	if e != nil {
		return nil, e
	}
	out := make([]domain.FutoJobRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, futoJobRecord(r))
	}
	return out, nil
}

// ClaimFutoJob 在 ctx 下领取支持的真实队首任务，无可领取行返回 nil，不生成新任务。
func (s *IdentityStore) ClaimFutoJob(ctx context.Context, supported []string, at time.Time) (*domain.FutoJobRecord, error) {
	r, e := s.queries.ClaimFutoJob(ctx, sqlcgen.ClaimFutoJobParams{At: at, Supported: supported})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	v := futoJobRecord(r)
	return &v, nil
}

// ReconcileFutoJobs 仅由持有原模块锁的正常启动调用，按原规则终结遗留 queued/running，不重新执行它们。
func (s *IdentityStore) ReconcileFutoJobs(ctx context.Context, at time.Time) ([]domain.FutoJobRecord, error) {
	rows, e := s.queries.ReconcileFutoJobs(ctx, &at)
	if e != nil {
		return nil, e
	}
	out := make([]domain.FutoJobRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, futoJobRecord(r))
	}
	return out, nil
}

// ReconcileFutoJobsExcept 在 ctx 下核对数据库恢复带回的活动账本，唯一排除当前恢复任务 id。
func (s *IdentityStore) ReconcileFutoJobsExcept(ctx context.Context, id string, at time.Time) ([]domain.FutoJobRecord, error) {
	rows, e := s.queries.ReconcileFutoJobsExcept(ctx, sqlcgen.ReconcileFutoJobsExceptParams{End: &at, ID: id})
	if e != nil {
		return nil, e
	}
	out := make([]domain.FutoJobRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, futoJobRecord(row))
	}
	return out, nil
}

// PersistRunningFutoJob 在 ctx 下保存 job 的原运行时字段，冲突保留恢复库现存行，不伪造 end/outcome。
func (s *IdentityStore) PersistRunningFutoJob(ctx context.Context, job domain.FutoJobRecord) error {
	return s.queries.PersistRunningFutoJob(ctx, sqlcgen.PersistRunningFutoJobParams{ID: job.Public.ID, Name: sqlcgen.FutoBackupsJobNameEnum(job.Public.Name), Data: job.Data, RepositoryId: job.Public.RepositoryID, LogFilePath: job.LogPath, QueuedAt: job.QueuedAt, Start: job.Start})
}

// FinishFutoJob 在 ctx 下保存真实终态，原行缺失时按原 upsert 恢复 data/path/时间；不覆盖现存 sequence。
func (s *IdentityStore) FinishFutoJob(ctx context.Context, job domain.FutoJobRecord, status string, outcome json.RawMessage, at time.Time) (domain.FutoJobRecord, error) {
	r, e := s.queries.FinishFutoJob(ctx, sqlcgen.FinishFutoJobParams{ID: job.Public.ID, Name: sqlcgen.FutoBackupsJobNameEnum(job.Public.Name), Data: job.Data, RepositoryId: job.Public.RepositoryID, Status: sqlcgen.FutoBackupsJobStatusEnum(status), LogFilePath: job.LogPath, QueuedAt: job.QueuedAt, Start: job.Start, Outcome: outcome, End: &at})
	return futoJobRecord(r), e
}

// QueueFutoJob 在 ctx 下创建原 UUID 和日志路径，data 仅持久化，不进入公开事件。
func (s *IdentityStore) QueueFutoJob(ctx context.Context, name, repository string, data json.RawMessage) (domain.FutoJobRecord, error) {
	id := domain.NewFutoUUID()
	r, e := s.queries.QueueFutoJob(ctx, sqlcgen.QueueFutoJobParams{ID: id, Name: sqlcgen.FutoBackupsJobNameEnum(name), Data: data, RepositoryId: repository, LogFilePath: "logs/jobs/" + id + ".jsonl"})
	return futoJobRecord(r), e
}

// QueueInactiveFutoJob 在 ctx 下按原 name 锁串行检查并插入；事务失败不发事件，已活动返回 nil。
func (s *IdentityStore) QueueInactiveFutoJob(ctx context.Context, name, repository string, data json.RawMessage) (*domain.FutoJobRecord, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	if e = q.LockFutoJobName(ctx, "futo_backups_jobs:"+name); e != nil {
		return nil, e
	}
	active, e := q.HasActiveFutoJobName(ctx, sqlcgen.FutoBackupsJobNameEnum(name))
	if e != nil {
		return nil, e
	}
	if active {
		return nil, nil
	}
	id := domain.NewFutoUUID()
	r, e := q.QueueFutoJob(ctx, sqlcgen.QueueFutoJobParams{ID: id, Name: sqlcgen.FutoBackupsJobNameEnum(name), Data: data, RepositoryId: repository, LogFilePath: "logs/jobs/" + id + ".jsonl"})
	if e != nil {
		return nil, e
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, e
	}
	v := futoJobRecord(r)
	return &v, nil
}

// SetFutoRestoreAwaitingContinue 在 ctx 下保存原数据库恢复标志；仅在处理器全部已执行步骤成功后调用。
func (s *IdentityStore) SetFutoRestoreAwaitingContinue(ctx context.Context, databaseRestored bool) error {
	raw, e := domain.FutoJSON(struct {
		IsAwaiting       bool `json:"isAwaiting"`
		DatabaseRestored bool `json:"databaseRestored"`
	}{true, databaseRestored})
	if e != nil {
		return e
	}
	return s.SetFutoOnboardingConfig(ctx, domain.FutoRestoreContinue, raw)
}

// CancelQueuedFutoJob 在 ctx 下只取消尚未领取的 id，没有改到行时返回 nil。
func (s *IdentityStore) CancelQueuedFutoJob(ctx context.Context, id string, at time.Time) (*domain.FutoJobRecord, error) {
	r, e := s.queries.CancelQueuedFutoJob(ctx, sqlcgen.CancelQueuedFutoJobParams{ID: id, End: &at})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	v := futoJobRecord(r)
	return &v, nil
}

// SaveFutoJobMetrics 在 ctx 下局部保存真实统计，未提供字段不会抹掉已保存结果。
func (s *IdentityStore) SaveFutoJobMetrics(ctx context.Context, id string, p domain.FutoMetricPatch) (json.RawMessage, error) {
	var status *sqlcgen.FutoBackupsLastBackupStatusEnum
	if p.Status != nil {
		value := sqlcgen.FutoBackupsLastBackupStatusEnum(*p.Status)
		status = &value
	}
	r, e := s.queries.SaveFutoJobMetrics(ctx, sqlcgen.SaveFutoJobMetricsParams{RepositoryID: id, SizeBytes: p.Size, LastBackup: p.LastBackup, BackupStatus: status, Duration: p.Duration})
	if e != nil {
		return nil, e
	}
	return futoMetricJSON(r), nil
}

// CancelQueuedFutoRepositoryJobs 在 ctx 下按原单 UPDATE 取消仓库队列，at 为真实毫秒时间。
func (s *IdentityStore) CancelQueuedFutoRepositoryJobs(ctx context.Context, id string, at time.Time) ([]domain.FutoJobRecord, error) {
	rows, e := s.queries.CancelQueuedFutoRepositoryJobs(ctx, sqlcgen.CancelQueuedFutoRepositoryJobsParams{RepositoryId: id, End: &at})
	if e != nil {
		return nil, e
	}
	out := make([]domain.FutoJobRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, futoJobRecord(row))
	}
	return out, nil
}
