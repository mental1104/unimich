package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// restoreStatus 更新本服务代状态并按原私有/公开房间发布，不因前端取消观察而取消实际恢复。
func (s *Maintenance) restoreStatus(ctx context.Context, status domain.MaintenanceStatus) {
	s.ReceiveStatus(status)
	_ = s.events.MaintenanceStatus(ctx, status)
}

// startDatabaseRestore 为已验证 action 建立由服务代管理的后台任务；HTTP 仅受理 201，业务成功以退出维护终态为准。
// 本 goroutine 拥有操作锁/子进程，Close 负责取消和等待；错误只对合法维护身份公开，匿名状态由 Status 脱敏。
func (s *Maintenance) startDatabaseRestore(action domain.MaintenanceAction) {
	s.work.Add(1)
	go func() {
		defer s.work.Done()
		ctx := s.ctx
		operation, acquired, e := s.restorer.AcquireRestore(ctx)
		if e == nil && !acquired {
			return
		}
		if acquired {
			defer operation.Close()
			start := domain.MaintenanceAction{Action: "start"}
			e = s.store.SaveMaintenance(ctx, domain.MaintenanceState{Active: true, Secret: s.secret, Action: &start})
			if e == nil {
				zero := float64(0)
				s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "restore_database", Task: "ready", Progress: &zero})
				name := ""
				if action.RestoreBackupFilename != nil {
					name = *action.RestoreBackupFilename
				}
				e = operation.Restore(ctx, name, func(task string, value float64) {
					s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "restore_database", Task: task, Progress: &value})
				})
				if e == nil {
					e = s.SetAction(ctx, domain.MaintenanceAction{Action: "end"})
				}
			}
		}
		if e != nil && ctx.Err() == nil {
			s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "restore_database", Task: "error", Error: "Error: " + e.Error()})
		}
	}()
}
