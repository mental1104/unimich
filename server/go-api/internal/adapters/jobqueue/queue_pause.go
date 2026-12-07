package jobqueue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/redis/go-redis/v9"
	"log/slog"
	"math"
	"time"
)

const pauseIntentKey = "immich_fork:pipeline:pauses:v1"

// QueuePauses 在原 advisory lock 853 下协调 Fork 意图和 BullMQ；pool/queues 为借用依赖，本适配器不关闭它们。
type QueuePauses struct {
	pool               *pgxpool.Pool
	queues             *ManualJobs
	enabled            bool
	duration, interval time.Duration
}

// NewQueuePauses 使用已经校验的 enabled/durationMs/intervalMs 创建协调器；不会启动定时器或修改队列。
func NewQueuePauses(pool *pgxpool.Pool, queues *ManualJobs, enabled bool, durationMs, intervalMs int64) *QueuePauses {
	return &QueuePauses{pool: pool, queues: queues, enabled: enabled, duration: time.Duration(durationMs) * time.Millisecond, interval: time.Duration(intervalMs) * time.Millisecond}
}

// PipelinePolicy 在 ctx 下读取每个原照片链路队列的暂停标记与原意图；任一失败整体失败，不伪装为空或自动修复。
// 与原 getPolicy 一样不取得写锁；并发变更可能在本次读取期间发生，不承诺原子全局快照。
func (p *QueuePauses) PipelinePolicy(ctx context.Context) (domain.PipelinePolicy, error) {
	out := domain.PipelinePolicy{Enabled: p.enabled, DurationMs: p.duration.Milliseconds(), Queues: []domain.PipelineQueuePolicy{}}
	for _, name := range domain.PipelineQueues() {
		paused, e := p.queues.queues[name].IsPaused(ctx)
		if e != nil {
			return out, e
		}
		intent, e := p.read(ctx, name)
		if e != nil {
			return out, e
		}
		out.Queues = append(out.Queues, domain.PipelineQueuePolicy{Name: name, IsPaused: paused, Pause: intent})
	}
	return out, nil
}

// withLock 在 ctx 下借用独立连接持有原单参数锁 853，执行 callback；跨进程和同进程并发均串行。
// 解锁使用独立短时 context；解锁失败立即关闭连接，禁止把仍可能持锁的会话归还池。
func (p *QueuePauses) withLock(ctx context.Context, callback func() error) (err error) {
	conn, err := p.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, e := conn.Exec(cleanup, "SELECT pg_advisory_unlock($1)", int64(853)); e != nil {
			_ = conn.Conn().Close(cleanup)
			err = errors.Join(err, e)
		}
	}()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(853)); err != nil {
		return err
	}
	return callback()
}

// PauseQueue 在 ctx 下为 name 先写入意图再调用官方 Pause；temporary 关闭或非照片链路时写入 persistent/null。
func (p *QueuePauses) PauseQueue(ctx context.Context, name string, temporary bool) error {
	q := p.queues.queues[name]
	if q == nil {
		return errors.New("unsupported queue")
	}
	return p.withLock(ctx, func() error {
		now := time.Now().UnixMilli()
		pause := domain.QueuePause{Mode: "persistent", PausedAt: now}
		if p.enabled && domain.IsPipelineQueue(name) && temporary {
			resume := now + p.duration.Milliseconds()
			pause.Mode = "temporary"
			pause.ResumeAt = &resume
		}
		raw, err := json.Marshal(pause)
		if err != nil {
			return err
		}
		if err = p.queues.client.HSet(ctx, pauseIntentKey, name, raw).Err(); err != nil {
			return err
		}
		return q.Pause(ctx)
	})
}

// ResumeQueue 在 ctx 下为 name 先恢复原生队列再删除意图，避免 Redis/队列失败时误丢后续恢复依据。
func (p *QueuePauses) ResumeQueue(ctx context.Context, name string) error {
	q := p.queues.queues[name]
	if q == nil {
		return errors.New("unsupported queue")
	}
	return p.withLock(ctx, func() error {
		if err := q.Resume(ctx); err != nil {
			return err
		}
		return p.queues.client.HDel(ctx, pauseIntentKey, name).Err()
	})
}

// pauseMillis 校验 raw 为原 Zod safe integer，支持合法 JSON 指数数值；拒绝字符串、null 和超出精确整数范围的值。
func pauseMillis(raw json.RawMessage) (int64, error) {
	raw = bytes.TrimSpace(raw)
	var value float64
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &value) != nil || math.Trunc(value) != value || math.Abs(value) > 9007199254740991 {
		return 0, errors.New("invalid pipeline pause record")
	}
	return int64(value), nil
}

// read 在 ctx 下读取 name 的原 Fork 记录；缺失/空值返回 nil，损坏记录返回固定错误并保持维护暂停不动。
func (p *QueuePauses) read(ctx context.Context, name string) (*domain.QueuePause, error) {
	raw, err := p.queues.client.HGet(ctx, pauseIntentKey, name).Result()
	if errors.Is(err, redis.Nil) || err == nil && raw == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	var mode string
	if json.Unmarshal([]byte(raw), &fields) != nil || json.Unmarshal(fields["mode"], &mode) != nil || (mode != "temporary" && mode != "persistent") || len(fields["resumeAt"]) == 0 {
		return nil, errors.New("invalid pipeline pause record")
	}
	paused, err := pauseMillis(fields["pausedAt"])
	if err != nil {
		return nil, err
	}
	result := &domain.QueuePause{Mode: mode, PausedAt: paused}
	if string(bytes.TrimSpace(fields["resumeAt"])) != "null" {
		resume, err := pauseMillis(fields["resumeAt"])
		if err != nil {
			return nil, err
		}
		result.ResumeAt = &resume
	}
	return result, nil
}

// Reconcile 在 ctx 下按原顺序恢复到期临时暂停；无意图的历史暂停领取完整宽限期，persistent 永远不自动恢复。
// 已恢复队列的残留意图会清理；损坏记录立即返回错误，后续周期重试，禁止绕过记录恢复维护任务。
func (p *QueuePauses) Reconcile(ctx context.Context) error {
	if !p.enabled {
		return nil
	}
	return p.withLock(ctx, func() error {
		for _, name := range domain.PipelineQueues() {
			pause, err := p.read(ctx, name)
			if err != nil {
				return err
			}
			q := p.queues.queues[name]
			paused, err := q.IsPaused(ctx)
			if err != nil {
				return err
			}
			if !paused {
				if err = p.queues.client.HDel(ctx, pauseIntentKey, name).Err(); err != nil {
					return err
				}
				continue
			}
			if pause == nil {
				now := time.Now().UnixMilli()
				resume := now + p.duration.Milliseconds()
				raw, err := json.Marshal(domain.QueuePause{Mode: "temporary", PausedAt: now, ResumeAt: &resume})
				if err != nil {
					return err
				}
				if err = p.queues.client.HSet(ctx, pauseIntentKey, name, raw).Err(); err != nil {
					return err
				}
			} else if pause.Mode == "temporary" && pause.ResumeAt != nil && *pause.ResumeAt <= time.Now().UnixMilli() {
				if err = q.Resume(ctx); err != nil {
					return err
				}
				if err = p.queues.client.HDel(ctx, pauseIntentKey, name).Err(); err != nil {
					return err
				}
				slog.Info("Automatically resumed photo pipeline queue", "queue", name)
			}
		}
		return nil
	})
}

// Watch 由装配层仅启动一次；启动立即巡检，再按 interval 巡检，ctx 取消时退出且保留持久化期限。
// 单 goroutine 避免本进程定时巡检重叠；错误记录固定上下文，后续周期继续，不记录原 Redis 内容。
func (p *QueuePauses) Watch(ctx context.Context) {
	if !p.enabled {
		return
	}
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		if err := p.Reconcile(ctx); err != nil && ctx.Err() == nil {
			slog.Error("Pipeline pause check failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
