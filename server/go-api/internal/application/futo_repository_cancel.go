package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// CancelRepository 在 ctx 下取消仓库全部 queued，再终止 running；本代任务必须完成最终写入后才允许删除账本。
// 远端实例任务与原版一样仅发送取消事件，不假称已等待远端终止；返回后调用方继续原数据库事务。
func (s *FutoJobs) CancelRepository(ctx context.Context, id string) error {
	rows, e := s.store.CancelQueuedFutoRepositoryJobs(ctx, id, time.Now().UTC().Truncate(time.Millisecond))
	if e != nil {
		return e
	}
	for _, row := range rows {
		raw, _ := domain.FutoJSON(struct {
			Status string  `json:"status"`
			End    *string `json:"end,omitempty"`
		}{row.Public.Status, row.Public.End})
		if e = s.events.JobUpdated(ctx, row.Public.ID, row.Public.RepositoryID, raw); e != nil {
			return e
		}
		s.settleWaiter(row.Public.ID, errors.New("cancelled"))
	}
	running, e := s.store.FutoJobs(ctx, id)
	if e != nil {
		return e
	}
	for _, row := range running {
		if row.Public.Status != "running" {
			continue
		}
		s.mutex.Lock()
		active := s.running
		if active != nil && active.row.Public.ID == row.Public.ID {
			active.cancel()
			s.mutex.Unlock()
		} else {
			s.pending[row.Public.ID] = true
			s.mutex.Unlock()
			if e = s.events.JobCancelled(ctx, row.Public.ID); e != nil {
				return e
			}
		}
	}
	s.mutex.Lock()
	active := s.running
	s.mutex.Unlock()
	if active != nil && active.row.Public.RepositoryID == id {
		select {
		case <-active.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
