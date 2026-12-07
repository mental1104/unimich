package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// SetSupport 在 HTTP/执行器开始受理前注入本代支持模式；运行过程中不允许替换此依赖。
func (s *FutoJobs) SetSupport(support *FutoSupport) { s.support = support }

// activeRestorePointID 返回本代正在运行的恢复点 ID 副本；同一互斥锁保护替换和完成窗口。
func (s *FutoJobs) activeRestorePointID() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.running != nil && s.running.row.Public.Name == "repository-restore-from-point" {
		return s.running.row.Public.ID
	}
	return ""
}

// SetRestorePointHooks 在 HTTP 开始受理前装配真实数据库恢复与模块重新初始化；两钩子必须同时有效。
// restore 只接原标签 basename；bootstrap 不得重启 API 或将失败改成 ready。
func (s *FutoJobs) SetRestorePointHooks(restore func(context.Context, string) error, bootstrap func(context.Context) error) {
	s.restoreDatabase = restore
	s.rebootstrap = bootstrap
}

// persistRunning 在 ctx 下读取本代当前任务并按原不覆盖规则写回恢复后的数据库，不把日志进度写入 outcome。
func (s *FutoJobs) persistRunning(ctx context.Context) error {
	s.mutex.Lock()
	active := s.running
	var row domain.FutoJobRecord
	if active != nil {
		row = active.row
	}
	s.mutex.Unlock()
	if active == nil {
		return nil
	}
	return s.store.PersistRunningFutoJob(ctx, row)
}

// Reinitialize 在 ctx 下按原 bootstrap 核对活动任务，但保留当前运行的恢复点；不另起领取循环/进度时钟。
func (s *FutoJobs) Reinitialize(ctx context.Context) error {
	if !s.hasLock() {
		return nil
	}
	s.mutex.Lock()
	id := ""
	if s.running != nil {
		id = s.running.row.Public.ID
	}
	s.mutex.Unlock()
	var rows []domain.FutoJobRecord
	var e error
	if id == "" {
		rows, e = s.store.ReconcileFutoJobs(ctx, time.Now().UTC().Truncate(time.Millisecond))
	} else {
		rows, e = s.store.ReconcileFutoJobsExcept(ctx, id, time.Now().UTC().Truncate(time.Millisecond))
	}
	if e != nil {
		return e
	}
	for _, row := range rows {
		if row.Public.Name == "repository-backup" {
			s.telemetry.RepositoryTelemetry("Backup finished", map[string]any{"repositoryId": row.Public.RepositoryID, "lastBackupStatus": "incomplete", "error": "Interrupted before it could report a result, reconciled at startup"})
		}
	}
	return nil
}

// Reinitialize 在 ctx 下清除旧计划登记并按恢复库重建，沿用已有秒时钟；不取消原已在执行的计划回调。
func (s *FutoSchedules) Reinitialize(ctx context.Context) error {
	s.mutex.Lock()
	s.entries = map[string]*futoScheduleEntry{}
	s.mutex.Unlock()
	rows, e := s.store.FutoSchedules(ctx)
	if e != nil {
		return e
	}
	for _, row := range rows {
		if e = s.register(ctx, row, false); e != nil {
			return e
		}
	}
	return nil
}
