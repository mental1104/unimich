package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"path/filepath"
)

// SetRollbackJobs 在服务代开始监听/恢复动作前绑定真实 FUTO 执行器；运行中不可替换。
func (s *Maintenance) SetRollbackJobs(jobs *FutoJobs) { s.rollbackJobs = jobs }

// maintenanceRollbackError 保留原已知 Nest 异常名称；不把数据库凭据或任意响应正文写入日志。
func maintenanceRollbackError(e error) string {
	var f *domain.Fault
	if errors.As(e, &f) {
		name := "Error"
		switch f.Kind {
		case domain.Missing:
			name = "NotFoundException"
		case domain.Invalid:
			name = "BadRequestException"
		case domain.Unauthenticated:
			name = "UnauthorizedException"
		}
		return name + ": " + f.Message
	}
	return "Error: " + e.Error()
}

// startRollback 拥有原维护互斥锁，依次恢复文件并按快照标签恢复数据库；无标签进入选择恢复状态。
// 已受理动作受服务代 ctx 管理；Close 取消并等待，不因客户端断连或停止轮询而中止实际恢复。
func (s *Maintenance) startRollback(action domain.MaintenanceAction) {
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
		}
		jobID := ""
		if e == nil {
			start := domain.MaintenanceAction{Action: "start"}
			e = s.store.SaveMaintenance(ctx, domain.MaintenanceState{Active: true, Secret: s.secret, Action: &start})
		}
		if e == nil && (action.RollbackRepositoryID == nil || *action.RollbackRepositoryID == "" || action.RollbackSnapshotID == nil || *action.RollbackSnapshotID == "") {
			e = errors.New("Expected rollbackRepositoryId and rollbackSnapshotId but they're missing!")
		}
		if e == nil {
			s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "rollback"})
			if s.rollbackJobs == nil {
				e = ErrMaintenanceActionUnavailable
			} else {
				var task *FutoRollbackTask
				task, e = s.rollbackJobs.PrepareRollback(ctx, *action.RollbackRepositoryID, *action.RollbackSnapshotID)
				if e == nil {
					jobID = task.JobID
					s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "rollback", FutoBackupsJobID: jobID})
					e = task.Await(ctx)
					if e == nil {
						if task.DatabaseBackupName == "" {
							e = s.SetAction(ctx, domain.MaintenanceAction{Action: "select_database_restore"})
						} else {
							zero := float64(0)
							s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "restore_database", Task: "ready", Progress: &zero})
							e = operation.Restore(ctx, filepath.Base(task.DatabaseBackupName), func(stage string, progress float64) {
								s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "restore_database", Task: stage, Progress: &progress})
							})
							if e == nil {
								e = s.SetAction(ctx, domain.MaintenanceAction{Action: "end"})
							}
						}
					}
				}
			}
		}
		if e != nil && ctx.Err() == nil {
			s.restoreStatus(ctx, domain.MaintenanceStatus{Active: true, Action: "rollback", Task: "error", Error: maintenanceRollbackError(e), FutoBackupsJobID: jobID})
		}
	}()
}

// StartFutoRollback 保留正常 Immich 钩子的固定用户名与参数；backupFileName 原钩子未接收，不据此覆盖标签。
func (s *Maintenance) StartFutoRollback(ctx context.Context, repository, snapshot string) (string, error) {
	return s.Start(ctx, domain.MaintenanceAction{Action: "rollback", RollbackRepositoryID: &repository, RollbackSnapshotID: &snapshot}, "futo-backups-rollback")
}
