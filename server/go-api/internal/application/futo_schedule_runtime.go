package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"log/slog"
	"strconv"
	"time"
)

// futoScheduleEntry 保存本代 cron 集合与单计划运行标志，所有字段受 FutoSchedules.mutex 保护。
type futoScheduleEntry struct {
	id           string
	cron         domain.FutoCron
	paused, busy bool
}

// register 在 ctx 下解析真实表达式并更新本代登记，update 必须已存在；活跃不可能日期保留原失败边界。
func (s *FutoSchedules) register(ctx context.Context, row domain.FutoScheduleStatus, update bool) error {
	expression := row.Cron
	// 原 resolveCron 每次都会读取/补齐安装身份，即使表达式不是三个分散宏。
	raw, e := s.store.FutoScheduleIdentity(ctx)
	if e != nil {
		return e
	}
	defaults, e := scheduleDefaults(raw)
	if e != nil {
		return e
	}
	switch expression {
	case "@daily":
		expression = defaults.Daily
	case "@weekly":
		expression = defaults.Weekly
	case "@monthly":
		expression = defaults.Monthly
	}
	parsed, e := domain.ParseFutoCron(expression)
	if e != nil {
		return e
	}
	if !row.Paused {
		if _, ok := parsed.Next(time.Now().In(s.location)); !ok {
			return errors.New("backup cron has no future execution")
		}
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	previous, exists := s.entries[row.ID]
	if exists != update {
		return errors.New("backup cron registration mismatch")
	}
	entry := &futoScheduleEntry{id: row.ID, cron: parsed, paused: row.Paused}
	if previous != nil {
		entry.busy = previous.busy
	}
	s.entries[row.ID] = entry
	return nil
}

// Start 在 ctx 下重建原已有计划登记并启动本代秒时钟；恢复健康探针不得调用。
// 不把这一步视为完整 FUTO bootstrap，任务执行/启动恢复仍由后续模块负责。
func (s *FutoSchedules) Start(ctx context.Context) error {
	rows, e := s.store.FutoSchedules(ctx)
	if e != nil {
		return e
	}
	for _, row := range rows {
		if e = s.register(ctx, row, false); e != nil {
			return e
		}
	}
	run, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.waiting.Add(1)
	go func() {
		defer s.waiting.Done()
		for {
			next := time.Now().Truncate(time.Second).Add(time.Second)
			timer := time.NewTimer(time.Until(next))
			select {
			case <-run.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			// 原 cron waitForCompletion 跳过仍在执行的同计划；锁只保护选择，不持锁执行 SQL/网络。
			now := time.Now()
			if now.Sub(next) > 250*time.Millisecond {
				continue
			}
			at := now.In(s.location)
			s.mutex.Lock()
			ids := []string{}
			for id, entry := range s.entries {
				if !entry.paused && !entry.busy && entry.cron.Matches(at) {
					entry.busy = true
					ids = append(ids, id)
				}
			}
			s.mutex.Unlock()
			for _, id := range ids {
				s.waiting.Add(1)
				go func(id string) {
					defer s.waiting.Done()
					defer func() {
						s.mutex.Lock()
						if current := s.entries[id]; current != nil {
							current.busy = false
						}
						s.mutex.Unlock()
					}()
					if e := s.runSchedule(run, id); e != nil && run.Err() == nil {
						slog.Warn("Backup schedule execution failed")
					}
				}(id)
			}
		}
	}()
	return nil
}

// Close 停止本代时钟并取消/等待正在运行的计划，不修改任务终态或清空队列。
// 必须在 HTTP 已停止受理写入后调用，不能与 Start 并发。
func (s *FutoSchedules) Close() {
	if s.cancel != nil {
		s.cancel()
		s.waiting.Wait()
	}
}

// runSchedule 在 ctx 下按原模块锁、时间登记、备份去重/入队和等待顺序处理一个实际 tick。
// 空仓库只更新 lastRun；有仓库则等待所有新任务脱离活动态后记录 lastFinished，不伪造任务成功。
func (s *FutoSchedules) runSchedule(ctx context.Context, id string) error {
	if !s.hasLock() {
		return nil
	}
	row, e := s.store.FutoScheduleStatus(ctx, id)
	if e != nil {
		return e
	}
	if row == nil {
		return &domain.Fault{Kind: domain.Missing, Message: "Schedule not found"}
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	s.telemetry.RepositoryTelemetry("Running schedule for "+strconv.Itoa(len(row.Repositories))+" repositories", map[string]any{"scheduleId": id, "lastRun": at.Format("2006-01-02T15:04:05.000Z"), "repositories": row.Repositories})
	if e = s.store.MarkFutoScheduleRun(ctx, id, at, false); e != nil {
		return e
	}
	if e = s.emit(ctx, "ScheduleUpdate", id, map[string]string{"lastRun": at.Format("2006-01-02T15:04:05.000Z")}); e != nil {
		return e
	}
	if len(row.Repositories) == 0 {
		return nil
	}
	active, e := s.store.ActiveFutoBackupRepositories(ctx)
	if e != nil {
		return e
	}
	skip := map[string]bool{}
	for _, v := range active {
		skip[v] = true
	}
	repositories := []string{}
	for _, v := range row.Repositories {
		if !skip[v] {
			repositories = append(repositories, v)
		}
	}
	queued, e := s.store.QueueFutoScheduleBackups(ctx, repositories)
	if e != nil {
		return e
	}
	jobs := make([]string, 0, len(queued))
	for _, job := range queued {
		jobs = append(jobs, job.ID)
		if e = s.events.JobQueued(ctx, job); e != nil {
			return e
		}
	}
	// 原 skipped 指标属于后端运营指标，即使没有结构化遥测同意也发送；每项失败单独忽略。
	for _, id := range row.Repositories {
		if !skip[id] {
			continue
		}
		repository, err := s.store.FutoRepository(ctx, id)
		if err != nil || repository == nil {
			continue
		}
		backend, err := s.store.FutoBackend(ctx, repository.BackendID)
		if err != nil || backend == nil {
			continue
		}
		var configuration domain.FutoBackendConfiguration
		if json.Unmarshal(backend.Configuration, &configuration) == nil && configuration.Type == "yucca" {
			s.telemetry.BackupSkipped(configuration, repository.RemoteID)
		}
	}
	for len(jobs) > 0 {
		count, e := s.store.ActiveFutoScheduleJobs(ctx, jobs)
		if e != nil {
			return e
		}
		if count == 0 {
			break
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	at = time.Now().UTC().Truncate(time.Millisecond)
	if e = s.store.MarkFutoScheduleRun(ctx, id, at, true); e != nil {
		return e
	}
	s.telemetry.RepositoryTelemetry("Finished running schedule for "+strconv.Itoa(len(row.Repositories))+" repositories", map[string]any{"scheduleId": id, "lastFinished": at.Format("2006-01-02T15:04:05.000Z"), "repositories": row.Repositories})
	return s.emit(ctx, "ScheduleUpdate", id, map[string]string{"lastFinished": at.Format("2006-01-02T15:04:05.000Z")})
}
