package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"log/slog"
	"regexp"
	"sync"
	"time"
)

// TimelineDates 拥有 API 侧合并发现任务的生命周期；原后台仍拥有定时发现、消费和文件原子写入。
type TimelineDates struct {
	parent             context.Context
	cancel             context.CancelFunc
	store              ports.TimelineDateStore
	queue              ports.TimelineDateQueue
	mutex              sync.Mutex
	scanning, stopping bool
	work               sync.WaitGroup
}

// NewTimelineDates 借用 store/queue，创建可随进程停止取消的发现上下文，不立即扫描或创建任务。
func NewTimelineDates(parent context.Context, store ports.TimelineDateStore, queue ports.TimelineDateQueue) *TimelineDates {
	ctx, cancel := context.WithCancel(parent)
	return &TimelineDates{parent: ctx, cancel: cancel, store: store, queue: queue}
}

// Close 停止受理本代新发现并等待已开始发现退出，必须在 queue/数据库关闭之前调用。
func (s *TimelineDates) Close() {
	s.mutex.Lock()
	s.stopping = true
	s.cancel()
	s.mutex.Unlock()
	s.work.Wait()
}

// Progress 在 ctx 下按原范围读取账本和控制；状态优先级为 disabled、paused、running、queued、failed、idle。
func (s *TimelineDates) Progress(ctx context.Context) (domain.TimelineDateProgress, error) {
	counts, e := s.store.TimelineDateTotals(ctx)
	if e != nil {
		return domain.TimelineDateProgress{}, e
	}
	control, e := s.queue.Control(ctx)
	if e != nil {
		return domain.TimelineDateProgress{}, e
	}
	out := domain.TimelineDateProgress{Enabled: control.Enabled, TimelineDateTotals: counts, Backfill: control.Backfill, ActivatedAt: control.ActivatedAt, State: "idle"}
	switch {
	case !control.Enabled:
		out.State = "disabled"
	case control.Paused:
		out.State = "paused"
	case counts.Running > 0:
		out.State = "running"
	case counts.Queued > 0:
		out.State = "queued"
	case counts.Failed > 0:
		out.State = "failed"
	}
	return out, nil
}

// Command 在 ctx 下控制原独立队列；单资产 start/retry 不改变全局暂停或回填，已受理活跃任务保持幂等。
func (s *TimelineDates) Command(ctx context.Context, command string, id *string) (domain.TimelineDateProgress, error) {
	if !s.queue.Enabled() {
		return domain.TimelineDateProgress{}, fault(domain.Invalid, "Timeline date freeze is disabled")
	}
	var e error
	if id != nil {
		if command != "start" && command != "retry" {
			return domain.TimelineDateProgress{}, fault(domain.Invalid, "Invalid single asset command")
		}
		valid, e := s.store.TimelineDateImage(ctx, *id)
		if e != nil {
			return domain.TimelineDateProgress{}, e
		}
		if !valid {
			return domain.TimelineDateProgress{}, fault(domain.Invalid, "Image is unavailable")
		}
		job, e := s.queue.Job(ctx, *id)
		if e != nil {
			return domain.TimelineDateProgress{}, e
		}
		if job.Exists && (job.State == "active" || job.State == "waiting" || job.State == "delayed") {
			return s.Progress(ctx)
		}
		if job.Exists {
			if e = s.queue.Remove(ctx, *id); e != nil {
				return domain.TimelineDateProgress{}, e
			}
		}
		if e = s.store.QueueAssetTasks(ctx, []string{*id}, domain.TimelineDateTask, false); e != nil {
			return domain.TimelineDateProgress{}, e
		}
		if e = s.queue.Add(ctx, *id); e != nil {
			return domain.TimelineDateProgress{}, e
		}
		return s.Progress(ctx)
	}
	if command == "pause" {
		if e = s.queue.Pause(ctx); e != nil {
			return domain.TimelineDateProgress{}, e
		}
	} else {
		if command == "start" {
			if e = s.queue.SetBackfill(ctx); e != nil {
				return domain.TimelineDateProgress{}, e
			}
		} else if command == "retry" {
			ids, e := s.store.FailedTimelineDates(ctx)
			if e != nil {
				return domain.TimelineDateProgress{}, e
			}
			for _, id := range ids {
				job, e := s.queue.Job(ctx, id)
				if e != nil {
					return domain.TimelineDateProgress{}, e
				}
				if job.Exists && job.State != "failed" {
					continue
				}
				if e = s.store.QueueAssetTasks(ctx, []string{id}, domain.TimelineDateTask, false); e != nil {
					return domain.TimelineDateProgress{}, e
				}
				if job.Exists {
					e = s.queue.Retry(ctx, id)
				} else {
					e = s.queue.Add(ctx, id)
				}
				if e != nil {
					return domain.TimelineDateProgress{}, e
				}
			}
		}
		if e = s.queue.Resume(ctx); e != nil {
			return domain.TimelineDateProgress{}, e
		}
		s.requestReconciliation()
	}
	return s.Progress(ctx)
}

// requestReconciliation 合并本代重叠事件；先登记 wait 再起 goroutine，Close 不会在发现仍用连接时关闭依赖。
func (s *TimelineDates) requestReconciliation() {
	s.mutex.Lock()
	if s.stopping || s.scanning {
		s.mutex.Unlock()
		return
	}
	s.scanning = true
	s.work.Add(1)
	s.mutex.Unlock()
	go func() {
		defer s.work.Done()
		defer func() { s.mutex.Lock(); s.scanning = false; s.mutex.Unlock() }()
		if e := s.reconcile(s.parent); e != nil && s.parent.Err() == nil {
			slog.Error("Timeline discovery failed")
		}
	}()
}

// timelineFailureCode 只允许原大写错误码进入账本，不保存未知作业错误中的路径或 EXIF。
var timelineFailureCode = regexp.MustCompile(`^[A-Z_]+$`)

// reconcile 按原 100 个待执行预算发现元数据就绪图片；已存在原生失败任务只修复账本，不无限重投。
func (s *TimelineDates) reconcile(ctx context.Context) error {
	control, e := s.queue.Control(ctx)
	if e != nil {
		return e
	}
	if !control.Enabled || control.Paused {
		return nil
	}
	pending, e := s.queue.Pending(ctx)
	if e != nil {
		return e
	}
	budget := int64(100) - pending
	if budget <= 0 {
		return nil
	}
	var activated time.Time
	if !control.Backfill {
		if control.ActivatedAt == nil {
			return errors.New("invalid timeline activation")
		}
		activated, e = time.Parse(time.RFC3339Nano, *control.ActivatedAt)
		if e != nil {
			return errors.New("invalid timeline activation")
		}
	}
	rows, e := s.store.DiscoverTimelineDates(ctx, control.Backfill, activated, int32(budget))
	if e != nil {
		return e
	}
	for _, row := range rows {
		job, e := s.queue.Job(ctx, row.ID)
		if e != nil {
			return e
		}
		if job.Exists {
			if job.State == "failed" {
				code := job.FailedReason
				if !timelineFailureCode.MatchString(code) {
					code = "TIMELINE_QUEUE_FAILED"
				}
				if e = s.store.FailAssetTasks(ctx, []string{row.ID}, domain.TimelineDateTask, code); e != nil {
					return e
				}
			}
			continue
		}
		if !row.HasTask {
			if e = s.store.QueueAssetTasks(ctx, []string{row.ID}, domain.TimelineDateTask, false); e != nil {
				return e
			}
		}
		if e = s.queue.Add(ctx, row.ID); e != nil {
			return e
		}
	}
	return nil
}
