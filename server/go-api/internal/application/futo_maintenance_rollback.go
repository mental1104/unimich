package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"strings"
)

// FutoRollbackTask 持有已排队的真实原地恢复；Await 由唯一维护操作调用，不以受理 ID 代替终态。
type FutoRollbackTask struct {
	JobID              string
	DatabaseBackupName string
	jobs               *FutoJobs
	result             <-chan error
}

// Await 在 ctx 下等待真实恢复终态；完成或取消后释放本代等待者，持久化任务和日志仍保留。
func (t *FutoRollbackTask) Await(ctx context.Context) error {
	defer func() { t.jobs.mutex.Lock(); delete(t.jobs.waiters, t.JobID); t.jobs.mutex.Unlock() }()
	select {
	case e := <-t.result:
		return e
	case <-ctx.Done():
		return ctx.Err()
	}
}

// PrepareRollback 在 ctx 下先读取指定真实快照及数据库标签，再排队原地恢复；失败不生成占位任务。
// waiter 在 JobCreate 唤醒前注册，避免快速恢复完成丢失错误；文件按原 target=/ 恢复。
func (s *FutoJobs) PrepareRollback(ctx context.Context, id, snapshot string) (*FutoRollbackTask, error) {
	_, p, e := s.jobParameters(ctx, id)
	if e != nil {
		return nil, e
	}
	rows, e := s.tool.RunFutoRestic(ctx, p, []string{"snapshots", "--no-lock", snapshot}, nil)
	if e != nil {
		return nil, e
	}
	var selected []struct {
		Tags []string `json:"tags"`
	}
	for _, raw := range rows {
		if json.Unmarshal(raw, &selected) == nil {
			break
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("Cannot destructure property 'summary' of 'undefined' as it is undefined.")
	}
	dump := ""
	const prefix = "yucca.v1.immichBackupFileName="
	for _, tag := range selected[0].Tags {
		if strings.HasPrefix(tag, prefix) {
			dump = strings.TrimPrefix(tag, prefix)
			break
		}
	}
	data, _ := domain.FutoJSON(struct {
		RepositoryID string                    `json:"repositoryId"`
		SnapshotID   string                    `json:"snapshotId"`
		Options      domain.FutoRestoreOptions `json:"options"`
	}{id, snapshot, domain.FutoRestoreOptions{}})
	row, e := s.store.QueueFutoJob(ctx, "repository-restore", id, data)
	if e != nil {
		return nil, e
	}
	result := make(chan error, 1)
	s.mutex.Lock()
	s.waiters[row.Public.ID] = result
	s.mutex.Unlock()
	if e = s.JobQueued(ctx, row.Public); e != nil {
		s.mutex.Lock()
		delete(s.waiters, row.Public.ID)
		s.mutex.Unlock()
		return nil, e
	}
	return &FutoRollbackTask{JobID: row.Public.ID, DatabaseBackupName: dump, jobs: s, result: result}, nil
}
