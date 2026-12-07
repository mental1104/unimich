package postgres

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// CreateFutoSchedule 在 ctx 下保存已通过 create DTO 的原行，关联仍由应用逐项插入。
func (s *IdentityStore) CreateFutoSchedule(ctx context.Context, id string, p domain.FutoSchedulePatch) error {
	return s.queries.CreateFutoSchedule(ctx, sqlcgen.CreateFutoScheduleParams{ID: id, Name: *p.Name, Paused: *p.Paused, Cron: *p.Cron, Ordering: *p.Repositories})
}

// PatchFutoSchedule 在 ctx 下只更新 p 的存在字段；空 patch 保留原空 SET 导致的查询失败，不创建新行。
func (s *IdentityStore) PatchFutoSchedule(ctx context.Context, id string, p domain.FutoSchedulePatch) error {
	if p.Name == nil && p.Paused == nil && p.Cron == nil && p.Repositories == nil {
		return errors.New("empty backup schedule update")
	}
	arg := sqlcgen.PatchFutoScheduleParams{ID: id, HasName: p.Name != nil, HasPaused: p.Paused != nil, HasCron: p.Cron != nil, HasOrdering: p.Repositories != nil}
	if p.Name != nil {
		arg.Name = *p.Name
	}
	if p.Paused != nil {
		arg.Paused = *p.Paused
	}
	if p.Cron != nil {
		arg.Cron = *p.Cron
	}
	if p.Repositories != nil {
		arg.Ordering = *p.Repositories
	}
	return s.queries.PatchFutoSchedule(ctx, arg)
}

// FutoScheduleRepositories 在 ctx 下读取原未排序关联，不将输入 ordering 误当成现存关联。
func (s *IdentityStore) FutoScheduleRepositories(ctx context.Context, id string) ([]string, error) {
	return s.queries.ListFutoScheduleRepositoryIds(ctx, id)
}

// LinkFutoSchedule 在 ctx 下插入指定 plan/repository 关联，重复和外键错误原样传播。
func (s *IdentityStore) LinkFutoSchedule(ctx context.Context, id, repository string) error {
	return s.queries.LinkFutoScheduleRepository(ctx, sqlcgen.LinkFutoScheduleRepositoryParams{ScheduleId: id, RepositoryId: repository})
}

// UnlinkFutoSchedule 在 ctx 下只删除指定关联，缺失时幂等。
func (s *IdentityStore) UnlinkFutoSchedule(ctx context.Context, id, repository string) error {
	return s.queries.UnlinkFutoScheduleRepository(ctx, sqlcgen.UnlinkFutoScheduleRepositoryParams{ScheduleId: id, RepositoryId: repository})
}

// DeleteFutoSchedule 在 ctx 下删除原行，不修改其他计划或运行任务。
func (s *IdentityStore) DeleteFutoSchedule(ctx context.Context, id string) error {
	return s.queries.DeleteFutoSchedule(ctx, id)
}

// MarkFutoScheduleRun 在 ctx 下写入 at 的实际运行/完成时间，finished 为 true 时只更新完成字段。
func (s *IdentityStore) MarkFutoScheduleRun(ctx context.Context, id string, at time.Time, finished bool) error {
	return s.queries.MarkFutoScheduleRun(ctx, sqlcgen.MarkFutoScheduleRunParams{ID: id, At: at, Finished: finished})
}

// ActiveFutoBackupRepositories 返回真实 queued/running 备份的仓库 ID，不把其他任务算作备份去重。
func (s *IdentityStore) ActiveFutoBackupRepositories(ctx context.Context) ([]string, error) {
	return s.queries.ListActiveFutoBackupRepositories(ctx)
}

// QueueFutoScheduleBackups 在 ctx 下原子写入 repositories 对应的全部任务，空输入返回 []。
// 事务使多个生成查询保持原一次 INSERT 的全成全败与同一 queuedAt 默认时间；尚不表示任务执行完成。
func (s *IdentityStore) QueueFutoScheduleBackups(ctx context.Context, repositories []string) ([]domain.FutoJobStatus, error) {
	ids := make([]domain.FutoJobStatus, 0, len(repositories))
	if len(repositories) == 0 {
		return ids, nil
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	for _, repository := range repositories {
		id := domain.NewFutoUUID()
		row, err := q.QueueFutoScheduleBackup(ctx, sqlcgen.QueueFutoScheduleBackupParams{ID: id, RepositoryID: repository, LogPath: "logs/jobs/" + id + ".jsonl"})
		if err != nil {
			return nil, err
		}
		ids = append(ids, domain.FutoJobStatus{ID: row.ID, Name: string(row.Name), RepositoryID: row.RepositoryId, Status: string(row.Status), QueuedAt: row.QueuedAt.UTC().Format("2006-01-02T15:04:05.000Z")})
	}
	return ids, tx.Commit(ctx)
}

// ActiveFutoScheduleJobs 在 ctx 下查询仍在等待/运行的指定任务数，不伪造缺失任务的成功结果。
func (s *IdentityStore) ActiveFutoScheduleJobs(ctx context.Context, ids []string) (int64, error) {
	return s.queries.CountActiveFutoScheduleJobs(ctx, ids)
}
