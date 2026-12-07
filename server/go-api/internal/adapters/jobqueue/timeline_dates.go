package jobqueue

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"time"
)

const timelineDateQueueName = "fork-timeline-date-freeze"
const timelineDateControlKey = "immich_bull:fork-timeline-date-freeze:control"

// TimelineDates 只拥有独立队列连接，client 借用 ManualJobs；不创建消费者或执行文件写入。
type TimelineDates struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// Enabled 返回本代实际队列是否存在，不用远端可达性代替原启用配置。
func (s *TimelineDates) Enabled() bool { return s.queue != nil }

// NewTimelineDates 在 ctx 下按原开关注册独立队列；HSETNX 保留原 worker 已登记的 activatedAt，不重置重启边界。
func NewTimelineDates(ctx context.Context, addr, username, password string, db int, client *redis.Client, enabled bool) (*TimelineDates, error) {
	out := &TimelineDates{client: client}
	if !enabled {
		return out, nil
	}
	keep := new(bullmq.RemoveOnFinish)
	if e := json.Unmarshal([]byte("false"), keep); e != nil {
		return nil, e
	}
	q, e := bullmq.NewQueue(timelineDateQueueName, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Addr: addr, Username: username, Password: password, DB: db, Prefix: "immich_bull", PoolSize: 2}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: bullmq.BackoffExponential, Delay: 5000}, RemoveOnComplete: &bullmq.RemoveOnFinish{Age: bullmq.Int64(86400), Count: bullmq.Int64(1000)}, RemoveOnFail: keep, StackTraceLimit: bullmq.Int64(0)}})
	if e != nil {
		return nil, e
	}
	out.queue = q
	if e = client.HSetNX(ctx, timelineDateControlKey, "activatedAt", time.Now().UTC().Format("2006-01-02T15:04:05.000Z")).Err(); e != nil {
		_ = q.Close()
		return nil, e
	}
	return out, nil
}

// NewTimelineDates 复用当前 ManualJobs 的原 Redis 连接，只新增独立队列句柄；返回值须在 ManualJobs 之前关闭。
func (s *ManualJobs) NewTimelineDates(ctx context.Context, addr, username, password string, db int, enabled bool) (*TimelineDates, error) {
	return NewTimelineDates(ctx, addr, username, password, db, s.client, enabled)
}

// Close 关闭本独立队列，不关闭借用的共享 Redis 连接，不清除持久化控制或作业。
func (s *TimelineDates) Close() error {
	if s.queue != nil {
		return s.queue.Close()
	}
	return nil
}

// Control 在 ctx 下读取实际暂停及原哈希；停用返回空控制，不从旧队列继承表面启用状态。
func (s *TimelineDates) Control(ctx context.Context) (domain.TimelineDateControl, error) {
	if s.queue == nil {
		return domain.TimelineDateControl{}, nil
	}
	paused, e := s.queue.IsPaused(ctx)
	if e != nil {
		return domain.TimelineDateControl{}, e
	}
	raw, e := s.client.HGetAll(ctx, timelineDateControlKey).Result()
	out := domain.TimelineDateControl{Enabled: true, Paused: paused, Backfill: raw["backfill"] == "true"}
	if stamp, exists := raw["activatedAt"]; exists {
		out.ActivatedAt = &stamp
	}
	return out, e
}

// Pause 在 ctx 下暂停本队列，执行中作业仍由原 worker 完成。
func (s *TimelineDates) Pause(ctx context.Context) error { return s.queue.Pause(ctx) }

// Resume 在 ctx 下恢复本队列，不创建或重试任务。
func (s *TimelineDates) Resume(ctx context.Context) error { return s.queue.Resume(ctx) }

// SetBackfill 保存原控制字符串，不覆盖启用时间或其他字段。
func (s *TimelineDates) SetBackfill(ctx context.Context) error {
	return s.client.HSet(ctx, timelineDateControlKey, "backfill", "true").Err()
}

// Job 在 ctx 下返回原生状态及失败原因；不存在保留 Exists=false，查询错误必须传播。
func (s *TimelineDates) Job(ctx context.Context, id string) (domain.TimelineDateJob, error) {
	j, e := s.queue.Job(ctx, id)
	if e != nil || j == nil {
		return domain.TimelineDateJob{}, e
	}
	state, e := j.State(ctx)
	return domain.TimelineDateJob{Exists: true, State: string(state), FailedReason: j.FailedReason}, e
}

// Remove 只删除 ctx 下指定 id；不存在时与原 getJob 条件路径一样不另造错误。
func (s *TimelineDates) Remove(ctx context.Context, id string) error {
	j, e := s.queue.Job(ctx, id)
	if e != nil || j == nil {
		return e
	}
	return j.Remove(ctx, true)
}

// Add 在 ctx 下以原固定 ID、名字、负载和默认选项投递真实任务。
func (s *TimelineDates) Add(ctx context.Context, id string) error {
	_, e := addObserved(ctx, s.queue, "freeze-date", struct {
		ID string `json:"id"`
	}{id}, &bullmq.JobOptions{JobID: id})
	return e
}

// Retry 在 ctx 下重投原 failed 作业；不手工改写内部状态、清除失败栈或重置尝试计数。
func (s *TimelineDates) Retry(ctx context.Context, id string) error {
	j, e := s.queue.Job(ctx, id)
	if e != nil || j == nil {
		return e
	}
	return j.Retry(ctx, bullmq.StateFailed, nil)
}

// Pending 在 ctx 下读取原 waiting/active/delayed 预算，完成和失败历史不占用发现容量。
func (s *TimelineDates) Pending(ctx context.Context) (int64, error) {
	counts, e := s.queue.JobCounts(ctx, bullmq.StateWaiting, bullmq.StateActive, bullmq.StateDelayed)
	return counts[bullmq.StateWaiting] + counts[bullmq.StateActive] + counts[bullmq.StateDelayed], e
}
