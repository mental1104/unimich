package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

const contentInventoryQueue = "fork-content-inventory-v1"

// ContentIndexBatch 是固定 UUID 范围；Sample 限定本轮只交验样本，禁止封存全库。
// 范围、策略和任务 ID 入队后不变；不携带原片路径、用户信息或恢复配方。
type ContentIndexBatch struct {
	After, Through string
	Sample         bool
}

// ContentIndexProcessor 由用例层执行单个节点；ctx 取消必须停止 I/O。
// checkpoint 在每个文件提交后持久化进度并响应暂停，返回错误时由 BullMQ 有界重试。
type ContentIndexProcessor func(ctx context.Context, phase string, batch ContentIndexBatch, checkpoint func(any) error) (any, error)

// ContentIndexQueue 使用现有 Redis/BullMQ 前缀的独立队列，不启动消费者，不触碰已有队列。
// q/flows 由本对象拥有，调用者最后 Close；任务与失败证据不会自动删除。
type ContentIndexQueue struct {
	q       *bullmq.Queue
	flows   *bullmq.FlowProducer
	backend bullmq.BackendFactory
}

// NewContentIndexQueue 仅建立 addr 的队列句柄；认证值不进入日志，db 与原服务配置一致。
func NewContentIndexQueue(addr, username, password string, db int) (*ContentIndexQueue, error) {
	b := redisbackend.New(redisbackend.Options{Addr: addr, Username: username, Password: password, DB: db, Prefix: "immich_bull", PoolSize: 2})
	q, err := bullmq.NewQueue(contentInventoryQueue, &bullmq.QueueOptions{Backend: b, SkipMetasUpdate: true})
	if err != nil {
		return nil, err
	}
	f, err := bullmq.NewFlowProducer(&bullmq.FlowProducerOptions{Backend: b})
	if err != nil {
		_ = q.Close()
		return nil, err
	}
	return &ContentIndexQueue{q: q, flows: f, backend: b}, nil
}

// Close 释放本实例连接；不移除、重试或取消任何任务。
func (s *ContentIndexQueue) Close() { _ = s.flows.Close(); _ = s.q.Close() }

// Add 原子创建 scan 范围 → coverage → finish 的依赖树；失败子节点阻止父节点执行。
// runID 由调用者随机生成并保留；相同 ID 只用于观察/重试原计划，不能改变范围重投。
func (s *ContentIndexQueue) Add(ctx context.Context, runID string, batches []ContentIndexBatch, sample bool) (string, error) {
	if len(runID) != 32 || len(batches) > 5000 {
		return "", errors.New("Invalid inventory plan")
	}
	for _, c := range runID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", errors.New("Invalid inventory run ID")
		}
	}
	// 保留成功和失败节点供复核；三次失败后等待人工重试，不无限循环。
	keep := new(bullmq.RemoveOnFinish)
	if err := json.Unmarshal([]byte("false"), keep); err != nil {
		return "", err
	}
	node := func(phase, id string, data ContentIndexBatch) bullmq.FlowJob {
		return bullmq.FlowJob{Name: phase, QueueName: contentInventoryQueue, Data: data, Opts: &bullmq.JobOptions{JobID: id, Attempts: bullmq.Int64(3), RemoveOnComplete: keep, RemoveOnFail: keep, StackTraceLimit: bullmq.Int64(0)}}
	}
	root := node("finish", runID, ContentIndexBatch{Sample: sample})
	verify := node("coverage", runID+"-coverage", ContentIndexBatch{Sample: sample})
	for i, b := range batches {
		b.Sample = sample
		verify.Children = append(verify.Children, node("scan", fmt.Sprintf("%s-%d", runID, i), b))
	}
	root.Children = []bullmq.FlowJob{verify}
	_, err := s.flows.Add(ctx, root, nil)
	return runID, err
}

// Pause 阻止领取新作业；本原生消费者在下一文件边界等待，不强制中断文件读取。
func (s *ContentIndexQueue) Pause(ctx context.Context) error { return s.q.Pause(ctx) }

// Resume 恢复同一队列的等待作业及停在文件边界的作业，保留原始范围和进度。
func (s *ContentIndexQueue) Resume(ctx context.Context) error { return s.q.Resume(ctx) }

// Status 读取 id 的状态、进度和通用失败原因；不列出私人资产身份。
func (s *ContentIndexQueue) Status(ctx context.Context, id string) (any, error) {
	j, err := s.q.Job(ctx, id)
	if err != nil {
		return nil, err
	}
	if j == nil {
		return nil, errors.New("Inventory job missing")
	}
	state, err := j.State(ctx)
	if err != nil {
		return nil, err
	}
	return struct {
		ID, State, Progress, Failure string
		Result                       json.RawMessage
	}{j.ID, string(state), j.Progress.Raw(), j.FailedReason, j.ReturnValue}, nil
}

// Retry 只重试指定失败节点；已完成节点不重复执行，父节点保留原依赖。
func (s *ContentIndexQueue) Retry(ctx context.Context, id string) error {
	j, err := s.q.Job(ctx, id)
	if err != nil {
		return err
	}
	if j == nil {
		return errors.New("Inventory job missing")
	}
	return j.Retry(ctx, bullmq.JobState("failed"), nil)
}

// Run 创建单并发原生消费者，Redis 全局上限防止多个副本放大磁盘争用。
// 进程取消后作业留给 stalled 恢复；不清队列、不吞掉单文件失败、不启动全库扫描。
func (s *ContentIndexQueue) Run(ctx context.Context, process ContentIndexProcessor) error {
	if err := s.q.SetGlobalConcurrency(ctx, 1); err != nil {
		return err
	}
	w, err := bullmq.NewWorker(contentInventoryQueue, func(ctx context.Context, j *bullmq.Job) (any, error) {
		var batch ContentIndexBatch
		if err := json.Unmarshal(j.Data, &batch); err != nil {
			return nil, errors.New("Invalid inventory payload")
		}
		// 暂停期间只维护 BullMQ 锁，不持有数据库事务或原片句柄。
		checkpoint := func(progress any) error {
			if err := j.UpdateProgress(ctx, progress); err != nil {
				return err
			}
			for {
				paused, err := s.q.IsPaused(ctx)
				if err != nil {
					return err
				}
				if !paused {
					return nil
				}
				timer := time.NewTimer(500 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
		if err := checkpoint(struct{ Phase string }{j.Name}); err != nil {
			return nil, err
		}
		return process(ctx, j.Name, batch, checkpoint)
	}, &bullmq.WorkerOptions{Backend: s.backend, Name: "content-index-v1", Concurrency: 1, MaxStartedAttempts: 10})
	if err != nil {
		return err
	}
	defer w.Close()
	return w.Run(ctx)
}
