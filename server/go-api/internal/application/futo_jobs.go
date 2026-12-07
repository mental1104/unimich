package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"io"
	"log/slog"
	"sync"
	"time"
)

// futoRunningJob 保存本代实际任务、取消源和工具上下文；指针由 FutoJobs.mutex 保护。
type futoRunningJob struct {
	row       domain.FutoJobRecord
	cancel    context.CancelFunc
	execution *futoJobContext
	// done 由执行器退出时关闭；删除登记必须等最终持久化和事件完成，不能只等进程退出。
	done chan struct{}
}

// FutoJobs 执行真实原任务账本，持锁启动恢复、FIFO 领取和单任务运行；尚未迁移类型保留 queued 队首。
type FutoJobs struct {
	parent        context.Context
	store         ports.FutoJobStore
	repositories  *FutoRepositories
	integrations  *FutoIntegrations
	tool          ports.FutoResticJobs
	logs          ports.FutoJobLogs
	events        ports.FutoJobEvents
	telemetry     ports.FutoOnboardingTelemetry
	hasLock       func() bool
	statePath     string
	databaseDumps ports.FutoDatabaseDump
	restoreState  ports.FutoRestoreState
	// 恢复钩子只在装配、HTTP 启动前设置；执行中不更换依赖或借 API 重启冒充 bootstrap。
	restoreDatabase func(context.Context, string) error
	rebootstrap     func(context.Context) error
	support         *FutoSupport
	wake            chan struct{}
	cancel          context.CancelFunc
	waiting         sync.WaitGroup
	mutex           sync.Mutex
	running         *futoRunningJob
	pending         map[string]bool
	waiters         map[string]chan error
}

// NewFutoJobs 装配进程 parent、原存储/工具/日志/事件和实际锁判断，不在构造中运行或改写任务。
// statePath 为原状态目录；databaseDumps 提供数据库导出/清理，restoreState 提供真实配置恢复。
func NewFutoJobs(parent context.Context, store ports.FutoJobStore, repositories *FutoRepositories, integrations *FutoIntegrations, tool ports.FutoResticJobs, logs ports.FutoJobLogs, events ports.FutoJobEvents, telemetry ports.FutoOnboardingTelemetry, hasLock func() bool, statePath string, databaseDumps ports.FutoDatabaseDump, restoreState ports.FutoRestoreState) *FutoJobs {
	return &FutoJobs{parent: parent, store: store, repositories: repositories, integrations: integrations, tool: tool, logs: logs, events: events, telemetry: telemetry, hasLock: hasLock, statePath: statePath, databaseDumps: databaseDumps, restoreState: restoreState, wake: make(chan struct{}, 1), pending: map[string]bool{}, waiters: map[string]chan error{}}
}

// Start 在 ctx 下按原锁将遗留活动任务标为 incomplete，再等待新 JobCreate；健康探针不得调用。
// 执行已迁移任务；本步骤不自行标记 ready，装配层须等待全部真实初始化阶段完成。
func (s *FutoJobs) Start(ctx context.Context) error {
	if s.hasLock() {
		interrupted, e := s.store.ReconcileFutoJobs(ctx, time.Now().UTC().Truncate(time.Millisecond))
		if e != nil {
			return e
		}
		for _, row := range interrupted {
			if row.Public.Name == "repository-backup" {
				s.telemetry.RepositoryTelemetry("Backup finished", map[string]any{"repositoryId": row.Public.RepositoryID, "lastBackupStatus": "incomplete", "error": "Interrupted before it could report a result, reconciled at startup"})
			}
		}
	}
	run, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.waiting.Add(2)
	// 一个领取循环保持原串行任务顺序，重复唤醒合并但不丢失持久化 queued 行。
	go func() {
		defer s.waiting.Done()
		for {
			select {
			case <-run.Done():
				return
			case <-s.wake:
			}
			for run.Err() == nil && s.hasLock() {
				row, e := s.store.ClaimFutoJob(run, []string{"repository-backup", "repository-sync-metrics", "repository-prune", "repository-snapshot-forget", "repository-restore", "repository-restore-from-point"}, time.Now().UTC().Truncate(time.Millisecond))
				if e != nil {
					slog.Warn("Backup job claim failed")
					break
				}
				if row == nil {
					break
				}
				if e = s.execute(run, *row); e != nil && run.Err() == nil {
					slog.Warn("Backup job finalization failed")
				}
			}
		}
	}()
	// 原进度事件每秒从实际日志状态产生，不以定时增加百分比冒充工具反馈。
	go func() {
		defer s.waiting.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var last string
		for {
			select {
			case <-run.Done():
				return
			case <-ticker.C:
				s.mutex.Lock()
				active := s.running
				s.mutex.Unlock()
				if active == nil || active.execution == nil {
					continue
				}
				_, progress := active.execution.Snapshot()
				if progress != nil {
					raw, _ := domain.FutoJSON(progress)
					key := active.row.Public.ID + string(raw)
					if key != last {
						last = key
						_ = s.events.JobProgressed(run, active.row.Public.ID, active.row.Public.RepositoryID, *progress)
					}
				}
			}
		}
	}()
	return nil
}

// signal 只唤醒本代领取循环，队列内容始终由 SQL 决定。
func (s *FutoJobs) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Close 停止领取并取消当前真实子进程，等待任务终态持久化；不清空或重试遗留队列。
func (s *FutoJobs) Close() {
	if s.cancel != nil {
		s.cancel()
		s.waiting.Wait()
	}
}

// JobQueued 广播实际入队事件后唤醒执行器，供计划模块与手工入口共用。
func (s *FutoJobs) JobQueued(ctx context.Context, job domain.FutoJobStatus) error {
	defer s.signal()
	return s.events.JobQueued(ctx, job)
}

// ScheduleEvent 只转发原计划事件，执行器不改写计划状态。
func (s *FutoJobs) ScheduleEvent(ctx context.Context, kind, id string, value json.RawMessage) error {
	return s.events.ScheduleEvent(ctx, kind, id, value)
}

// queue 写入 name/repository 的真实原任务并发布 JobCreate，返回实际 ID。
func (s *FutoJobs) queue(ctx context.Context, name, repository string) (string, error) {
	data, _ := domain.FutoJSON(map[string]string{"repositoryId": repository})
	row, e := s.store.QueueFutoJob(ctx, name, repository, data)
	if e != nil {
		return "", e
	}
	if e = s.JobQueued(ctx, row.Public); e != nil {
		return "", e
	}
	return row.Public.ID, nil
}

// Backup 在 ctx 下保留原本地仓库/路径门禁，再入队，已受理操作脱离 HTTP 取消并受进程控制。
func (s *FutoJobs) Backup(ctx context.Context, id string) (string, error) {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	row, e := s.repositories.store.FutoRepository(ctx, id)
	if e != nil {
		return "", e
	}
	if row == nil {
		return "", &domain.Fault{Kind: domain.Missing, Message: "Repository not found locally"}
	}
	paths, e := s.repositories.store.FutoLocalRepositoryPaths(ctx, id)
	if e != nil {
		return "", e
	}
	if len(paths) == 0 {
		return "", &domain.Fault{Kind: domain.Invalid, Message: "Missing configuration paths"}
	}
	return s.queue(ctx, "repository-backup", id)
}

// List 在 ctx 下返回原仓库任务列表，列表不暴露运行进度或内部 data/path/sequence。
func (s *FutoJobs) List(ctx context.Context, repository string) ([]domain.FutoJobStatus, error) {
	rows, e := s.store.FutoJobs(ctx, repository)
	out := make([]domain.FutoJobStatus, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Public)
	}
	return out, e
}

// Get 在 ctx 下读取持久化行及本代实际进度；行被删除时保留原运行中任务回退。
func (s *FutoJobs) Get(ctx context.Context, id string) (*domain.FutoJobStatus, error) {
	row, e := s.store.FutoJob(ctx, id)
	if e != nil {
		return nil, e
	}
	s.mutex.Lock()
	active := s.running
	s.mutex.Unlock()
	if row == nil && active != nil && active.row.Public.ID == id {
		copy := active.row
		row = &copy
	}
	if row == nil {
		return nil, &domain.Fault{Kind: domain.Missing, Message: "Job not found"}
	}
	out := row.Public
	if active != nil && active.row.Public.ID == id && active.execution != nil {
		_, out.Progress = active.execution.Snapshot()
	}
	return &out, nil
}

// execute 为实际已领取行创建日志、运行对应处理器、关闭日志并 upsert 终态，然后广播原 JobUpdate。
func (s *FutoJobs) execute(parent context.Context, row domain.FutoJobRecord) error {
	start, _ := domain.FutoJSON(struct {
		Status string  `json:"status"`
		Start  *string `json:"start,omitempty"`
	}{row.Public.Status, row.Public.Start})
	if e := s.events.JobUpdated(parent, row.Public.ID, row.Public.RepositoryID, start); e != nil {
		return e
	}
	run, cancel := context.WithCancel(parent)
	defer cancel()
	writer, setupError := s.logs.CreateFutoJobLog(run, row.LogPath)
	if setupError != nil {
		writer = futoDiscardCloser{io.Discard}
	}
	execution := newFutoJobContext(run, writer)
	active := &futoRunningJob{row: row, cancel: cancel, execution: execution, done: make(chan struct{})}
	defer close(active.done)
	s.mutex.Lock()
	s.running = active
	if s.pending[row.Public.ID] {
		delete(s.pending, row.Public.ID)
		cancel()
	}
	s.mutex.Unlock()
	defer func() { s.mutex.Lock(); s.running = nil; s.mutex.Unlock() }()
	// 原支持日志在处理器之前扣次并绑定任务上下文；失败只降级本任务的观察能力。
	var support *futoSupportSession
	if s.support != nil {
		support = s.support.begin(run, row)
		if support != nil {
			run = domain.WithFutoSupportTrace(run, support)
		}
	}
	handlerError := setupError
	if handlerError == nil {
		handlerError = s.runHandler(run, row, execution)
	}
	status := "complete"
	if handlerError != nil {
		status = "failed"
		var exited *domain.FutoResticExit
		var warnings *domain.FutoWarnings
		if errors.As(handlerError, &warnings) || errors.As(handlerError, &exited) && exited.Code == 3 {
			status = "warn"
		}
		if run.Err() != nil {
			status = "cancelled"
			execution.Error("Error: Cancelled by user action")
		} else {
			if warnings != nil {
				for _, item := range warnings.Items {
					execution.Error("Error: " + item.Error())
				}
			} else {
				execution.Error("Error: " + handlerError.Error())
			}
		}
	}
	if support != nil {
		execution.supportFinished(support.finish())
	}
	outcome, _ := execution.Snapshot()
	_ = writer.Close()
	finish, cancelFinish := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancelFinish()
	ended := time.Now().UTC().Truncate(time.Millisecond)
	saved, e := s.store.FinishFutoJob(finish, row, status, outcome, ended)
	if e != nil {
		return e
	}
	update, _ := domain.FutoJSON(struct {
		Status  string          `json:"status"`
		Outcome json.RawMessage `json:"outcome"`
		End     *string         `json:"end,omitempty"`
	}{status, outcome, saved.Public.End})
	s.mutex.Lock()
	s.running = nil
	s.mutex.Unlock()
	if e = s.events.JobUpdated(finish, row.Public.ID, row.Public.RepositoryID, update); e != nil {
		return e
	}
	// 同一进程的同步 HTTP 等待者收到原处理器错误，保留 NotFound 等异常类别；不保留无限增长的终态缓存。
	s.settleWaiter(row.Public.ID, handlerError)
	return nil
}

// futoDiscardCloser 用于关闭接口适配，不拥有外部资源。
type futoDiscardCloser struct{ io.Writer }

// Close 对不拥有资源的 writer 无副作用。
func (futoDiscardCloser) Close() error { return nil }

// Cancel 在 ctx 下取消真实 queued 记录或当前子进程；终态任务保持幂等，缺失任务仍为 404。
// 已受理请求脱离 HTTP 取消，领取与上下文装配之间的窗口用本代 pending 标志转交，避免丢取消。
func (s *FutoJobs) Cancel(ctx context.Context, id string) error {
	ctx, release := s.repositories.operationContext(ctx)
	defer release()
	cancelled, e := s.store.CancelQueuedFutoJob(ctx, id, time.Now().UTC().Truncate(time.Millisecond))
	if e != nil {
		return e
	}
	if cancelled != nil {
		raw, _ := domain.FutoJSON(struct {
			Status string  `json:"status"`
			End    *string `json:"end,omitempty"`
		}{cancelled.Public.Status, cancelled.Public.End})
		if e = s.events.JobUpdated(ctx, id, cancelled.Public.RepositoryID, raw); e != nil {
			return e
		}
		s.settleWaiter(id, errors.New("cancelled"))
		return nil
	}
	row, e := s.store.FutoJob(ctx, id)
	if e != nil {
		return e
	}
	if row == nil {
		return &domain.Fault{Kind: domain.Missing, Message: "Job not found"}
	}
	if row.Public.Status == "running" {
		s.mutex.Lock()
		active := s.running
		if active != nil && active.row.Public.ID == id {
			active.cancel()
			s.mutex.Unlock()
			return nil
		}
		s.pending[id] = true
		s.mutex.Unlock()
		return s.events.JobCancelled(ctx, id)
	}
	return nil
}
