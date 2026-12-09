package schedule

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"log/slog"
	"sync"
	"time"
)

// NextWorkerDatabaseBackupTick 复用原六字段解析和原cron4墙钟/DST修正规则计算after之后触发，不创建轮询。
// expression接受原五/六字段及别名；after.Location为进程本地时区，无法找到八年内日期时返回错误。
func NextWorkerDatabaseBackupTick(after time.Time, expression string) (time.Time, error) {
	parsed, err := domain.ParseFutoCron(expression)
	if err != nil {
		return time.Time{}, err
	}
	wallStart := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), after.Second(), after.Nanosecond(), time.UTC)
	wall, ok := parsed.Next(wallStart)
	if !ok {
		return time.Time{}, errors.New("worker database backup cron date unavailable")
	}
	zone, now := after.Location(), time.Now()
	date := workerCronLocal(wall, now, zone)
	january := workerCronLocal(time.Date(date.Year(), 1, 1, 0, 0, 0, 0, time.UTC), now, zone)
	_, januaryOffset := january.Zone()
	_, dateOffset := date.Zone()
	if (wall.Hour() != date.Hour() || wall.Minute() != date.Minute()) && januaryOffset != dateOffset {
		for count := 0; count < 48*60; count++ {
			previous := date.Add(-time.Minute)
			_, offset := previous.Zone()
			if offset == januaryOffset {
				return date, nil
			}
			date = previous
		}
		return time.Time{}, errors.New("worker database backup cron transition unavailable")
	}
	hour, twoHours := date.Add(-time.Hour), date.Add(-2*time.Hour)
	if (hour.Hour() == date.Hour() || twoHours.Hour() == hour.Hour()) && hour.After(after) {
		date = hour
	}
	halfHour := date.Add(-30 * time.Minute)
	if (halfHour.Minute() == date.Minute() || hour.Minute() == halfHour.Minute()) && halfHour.After(after) {
		date = halfHour
	}
	return date, nil
}

// WorkerDatabaseBackupSchedule 拥有原backupDatabase的本地定时器和在途tick；更新只停止未来触发，不取消旧在途入队。
type WorkerDatabaseBackupSchedule struct {
	clock       func() time.Time
	mutex       sync.Mutex
	expression  string
	root        context.Context
	rootCancel  context.CancelFunc
	timerCancel context.CancelFunc
	done        chan struct{}
	pending     sync.WaitGroup
	closed      bool
}

// NewWorkerDatabaseBackupSchedule 借用clock，nil使用本地time.Now；不注册任务或建立数据库连接。
func NewWorkerDatabaseBackupSchedule(clock func() time.Time) *WorkerDatabaseBackupSchedule {
	if clock == nil {
		clock = time.Now
	}
	return &WorkerDatabaseBackupSchedule{clock: clock}
}

// ConfigureWorkerDatabaseBackup 在ctx下创建/更新expression与enabled；空更新保留旧表达式，非法表达式不停止旧计划。
// tick使用角色root而非短暂配置ctx；每次到期独立执行，Close取消并等待所有在途tick。
func (s *WorkerDatabaseBackupSchedule) ConfigureWorkerDatabaseBackup(ctx context.Context, expression string, enabled bool, tick func(context.Context) error) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed || tick == nil {
		return errors.New("worker database backup schedule unavailable")
	}
	if expression == "" && s.expression != "" {
		expression = s.expression
	}
	if _, err := domain.ParseFutoCron(expression); err != nil {
		return err
	}
	if s.timerCancel != nil {
		s.timerCancel()
		<-s.done
		s.timerCancel = nil
		s.done = nil
	}
	s.expression = expression
	if s.root == nil {
		s.root, s.rootCancel = context.WithCancel(ctx)
	}
	if !enabled {
		return nil
	}
	if _, err := NextWorkerDatabaseBackupTick(s.clock(), expression); err != nil {
		return err
	}
	child, cancel := context.WithCancel(s.root)
	s.timerCancel = cancel
	s.done = make(chan struct{})
	done := s.done
	root := s.root
	// 此协程只等待实际下次日期，不使用固定间隔空转；配置更新取消该代计时器但保留已启动tick。
	go func() {
		defer close(done)
		for child.Err() == nil {
			next, err := NextWorkerDatabaseBackupTick(s.clock(), expression)
			if err != nil {
				slog.Error("Worker database backup schedule failed", "error", err)
				return
			}
			timer := time.NewTimer(max(next.Sub(s.clock()), 0))
			select {
			case <-child.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if child.Err() != nil {
				return
			}
			s.pending.Add(1)
			go func() {
				defer s.pending.Done()
				if err := tick(root); err != nil && root.Err() == nil {
					slog.Error("Worker database backup enqueue failed", "error", err)
				}
			}()
		}
	}()
	return nil
}

// Close 幂等停止未来触发，取消角色入队ctx，再等待计时器与全部在途任务；不关闭借用队列或锁。
func (s *WorkerDatabaseBackupSchedule) Close() error {
	s.mutex.Lock()
	s.closed = true
	cancel, done, rootCancel := s.timerCancel, s.done, s.rootCancel
	s.mutex.Unlock()
	if rootCancel != nil {
		rootCancel()
	}
	if cancel != nil {
		cancel()
		<-done
	}
	s.pending.Wait()
	return nil
}
