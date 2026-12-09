package schedule

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// NextWorkerVersionTick 求 after 之后本地每小时 minute:00 的下一次触发，minute 必须为 0..59。
// 保留 cron 4.4.0 getNextDateFrom 的 UTC 墙钟、1 月参照及回拨修正规则，包括南半球/换日异常行为。
// 日期算法移植自 node-cron（MIT），Copyright © 2017 Nicholas Campbell；完整许可/来源见 runtime/notices/cron。
// 只计算明确版本表达式，不创建轮询；after 为角色当前时刻，zone 沿用它的位置。
func NextWorkerVersionTick(after time.Time, minute int) (time.Time, error) {
	if minute < 0 || minute > 59 {
		return time.Time{}, errors.New("invalid worker version cron minute")
	}
	wallStart := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), after.Second(), 0, time.UTC)
	wall := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), minute, 0, 0, time.UTC)
	if !wall.After(wallStart) {
		wall = wall.Add(time.Hour)
	}
	zone, now := after.Location(), time.Now()
	date := workerCronLocal(wall, now, zone)
	january := workerCronLocal(time.Date(date.Year(), 1, 1, 0, 0, 0, 0, time.UTC), now, zone)
	_, januaryOffset := january.Zone()
	_, dateOffset := date.Zone()
	if (wall.Hour() != date.Hour() || wall.Minute() != date.Minute()) && januaryOffset != dateOffset {
		// 原库向后找到分钟跳变边界；不能按全年所有缺失时刻统一补发，南半球 1 月可能已是 DST。
		for count := 0; count < 48*60; count++ {
			previous := date.Add(-time.Minute)
			_, offset := previous.Zone()
			if offset == januaryOffset {
				return date, nil
			}
			date = previous
		}
		return time.Time{}, errors.New("worker version cron transition boundary not found")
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

// workerCronLocal 按原 Luxon fixOffset 把 UTC 表示的 wall 解释为 zone 墙钟，now 提供当前偏移猜测。
// 缺失时刻向前移，重复小时由后续 cron 修正规则选择；返回指定位置的真实时刻，不读取配置或网络。
func workerCronLocal(wall, now time.Time, zone *time.Location) time.Time {
	_, original := now.In(zone).Zone()
	guess := wall.Add(-time.Duration(original) * time.Second).In(zone)
	_, next := guess.Zone()
	if next == original {
		return guess
	}
	guess = guess.Add(-time.Duration(next-original) * time.Second)
	_, final := guess.Zone()
	if next == final {
		return guess
	}
	return wall.Add(-time.Duration(min(next, final)) * time.Second).In(zone)
}

// WorkerVersionSchedule 拥有一个版本检查计时循环及已启动 tick；不持数据库连接，不负责领导权判断。
// clock 为本地时间时钟；调用 Close 前应停止该角色其他生产活动，tick 必须遵守取消。
type WorkerVersionSchedule struct {
	clock   func() time.Time
	mutex   sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	closed  bool
	pending sync.WaitGroup
}

// NewWorkerVersionSchedule 借用 clock，不立即创建计时器；nil 使用进程本地 time.Now。
func NewWorkerVersionSchedule(clock func() time.Time) *WorkerVersionSchedule {
	if clock == nil {
		clock = time.Now
	}
	return &WorkerVersionSchedule{clock: clock}
}

// ScheduleWorkerVersionCheck 在 ctx 生命周期注册唯一 minute 调度；重复注册报错，不覆盖已有计时器。
// tick 在到期后独立启动，保留原异步 onTick 可重叠语义；失败只记诊断，不停止后续小时。
func (s *WorkerVersionSchedule) ScheduleWorkerVersionCheck(ctx context.Context, minute int, tick func(context.Context) error) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed || s.done != nil || tick == nil {
		return errors.New("worker version schedule unavailable")
	}
	if _, err := NextWorkerVersionTick(s.clock(), minute); err != nil {
		return err
	}
	child, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		for child.Err() == nil {
			next, err := NextWorkerVersionTick(s.clock(), minute)
			if err != nil {
				slog.Error("Worker version schedule failed", "error", err)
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
				if err := tick(child); err != nil && child.Err() == nil {
						slog.Error("Worker version scheduled enqueue failed", "error", err)
				}
			}()
		}
	}()
	return nil
}

// Close 幂等取消计时循环，先等循环退出禁止新增 tick，再等待全部已启动 tick 收束。
// 不把发送取消信号当成关闭完成，关闭后不能重启同一对象。
func (s *WorkerVersionSchedule) Close() error {
	s.mutex.Lock()
	s.closed = true
	cancel, done := s.cancel, s.done
	s.mutex.Unlock()
	if cancel != nil {
		cancel()
		<-done
		s.pending.Wait()
	}
	return nil
}
