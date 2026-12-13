package jobqueue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/redis/go-redis/v9"
	"os"
	"time"

	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

const contentInventoryQueue = "fork-content-inventory-v1"

// contentInventoryConcurrency 同时限制本地和全局批次数；每批逐文件处理，避免副本放大磁盘争用。
const contentInventoryConcurrency = 2

// ContentIndexBatch 是固定 UUID 范围；Sample 限定本轮只交验样本，禁止封存全库。
// 范围、策略和任务 ID 入队后不变；不携带原片路径、用户信息或恢复配方。
type ContentIndexBatch = domain.ContentIndexRange

// ContentIndexProcessor 由用例层执行单个节点；ctx 取消必须停止 I/O。
// checkpoint 在每个文件提交后持久化进度并响应暂停，返回错误时由 BullMQ 有界重试。
type ContentIndexProcessor func(ctx context.Context, phase string, batch ContentIndexBatch, checkpoint func(any) error) (any, error)

// ContentIndexQueue 使用现有 Redis/BullMQ 前缀的独立队列，不启动消费者，不触碰已有队列。
// q/flows 由本对象拥有，调用者最后 Close；任务与失败证据不会自动删除。
type ContentIndexQueue struct {
	name    string
	ordered bool
	q       *bullmq.Queue
	flows   *bullmq.FlowProducer
	backend bullmq.BackendFactory
	control *redis.Client
}

// NewContentIndexQueue 仅建立 addr 的队列句柄；认证值不进入日志，db 与原服务配置一致。
// 显式启用有序调度时使用 v2 命名空间，API 与消费者必须同时配置；v1 的任务和依赖保持原样。
func NewContentIndexQueue(addr, username, password string, db int) (*ContentIndexQueue, error) {
	ordered := os.Getenv("IMMICH_FORK_CONTENT_INVENTORY_ORDERED") == "true"
	name := contentInventoryQueue
	if ordered {
		name = "fork-content-inventory-v2"
	}
	b := redisbackend.New(redisbackend.Options{Addr: addr, Username: username, Password: password, DB: db, Prefix: "immich_bull", PoolSize: 2})
	q, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: b, SkipMetasUpdate: true})
	if err != nil {
		return nil, err
	}
	f, err := bullmq.NewFlowProducer(&bullmq.FlowProducerOptions{Backend: b})
	if err != nil {
		_ = q.Close()
		return nil, err
	}
	return &ContentIndexQueue{name: name, ordered: ordered, q: q, flows: f, backend: b, control: redis.NewClient(&redis.Options{Addr: addr, Username: username, Password: password, DB: db, PoolSize: 2})}, nil
}

// Close 释放本实例连接；不移除、重试或取消任何任务。
func (s *ContentIndexQueue) Close() { _ = s.flows.Close(); _ = s.q.Close(); _ = s.control.Close() }

// Add 原子创建 scan 范围 → coverage → finish 的依赖树；失败子节点阻止父节点执行。
// runID 由调用者随机生成并保留；相同 ID 只用于观察/重试原计划，不能改变范围重投。
func (s *ContentIndexQueue) Add(ctx context.Context, runID string, batches []ContentIndexBatch, sample bool, seal ...bool) (string, error) {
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
		return bullmq.FlowJob{Name: phase, QueueName: s.name, Data: data, Opts: &bullmq.JobOptions{JobID: id, Attempts: bullmq.Int64(3), RemoveOnComplete: keep, RemoveOnFail: keep, StackTraceLimit: bullmq.Int64(0)}}
	}
	root := node("finish", runID, ContentIndexBatch{Sample: sample})
	verify := node("coverage", runID+"-coverage", ContentIndexBatch{Sample: sample})
	// 管理面完整回填显式携带 Seal，旧 CLI 和样本计划保持不自动封存。
	if len(seal) > 0 && seal[0] {
		root.Data = ContentIndexBatch{Sample: sample, Seal: true}
		verify.Data = ContentIndexBatch{Sample: sample, Seal: true}
	}
	if s.ordered {
		if sample {
			return "", errors.New("Ordered inventory requires a complete plan")
		}
		// 新调度的 scan 与 coverage 均由同一个文件调度器执行；保留 v1 命名空间供回退。
		verify.Children = []bullmq.FlowJob{node("scan", runID+"-scan", ContentIndexBatch{})}
	} else {
		for i, b := range batches {
			b.Sample = sample
			verify.Children = append(verify.Children, node("scan", fmt.Sprintf("%s-%d", runID, i), b))
		}
	}
	root.Children = []bullmq.FlowJob{verify}
	_, err := s.flows.Add(ctx, root, nil)
	return runID, err
}

// WithControl 用短期 Redis 锁串行管理命令；ctx 取消停止等待，释放时比较 token，不能删别人的锁。
func (s *ContentIndexQueue) WithControl(ctx context.Context, run func(context.Context) error) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(nonce[:])
	key := "immich_bull:" + s.name + ":control-lock"
	ok, err := s.control.SetNX(ctx, key, token, 30*time.Second).Result()
	if err != nil {
		return err
	}
	if !ok {
		return &domain.Fault{Kind: domain.Conflict, Message: "Inventory command in progress"}
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.control.Eval(cleanup, `if redis.call('get',KEYS[1])==ARGV[1] then return redis.call('del',KEYS[1]) end return 0`, []string{key}, token).Err()
	}()
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err = bounded.Err(); err != nil {
		return err
	}
	return run(bounded)
}

// Start 只投递给定 ranges，完整覆盖通过后允许封存；当前运行身份用于 Web 观察，不伪造完成。
func (s *ContentIndexQueue) Start(ctx context.Context, ranges []domain.ContentIndexRange) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	id := hex.EncodeToString(nonce[:])
	for i := range ranges {
		ranges[i].Seal = true
	}
	if _, err := s.Add(ctx, id, ranges, false, true); err != nil {
		return err
	}
	return s.control.HSet(ctx, "immich_bull:"+s.name+":meta", "contentRunId", id).Err()
}

// Overview 返回真实 BullMQ 计数、暂停标志及最多二十条失败/执行中作业；不读取或泄露照片路径。
func (s *ContentIndexQueue) Overview(ctx context.Context) (domain.ContentIndexQueueState, error) {
	var out domain.ContentIndexQueueState
	counts, err := s.q.JobCounts(ctx, bullmq.StateActive, bullmq.StateWaiting, bullmq.StatePaused, bullmq.StateWaitingChildren, bullmq.StateFailed, bullmq.StateCompleted, bullmq.StateDelayed)
	if err != nil {
		return out, err
	}
	out.Counts = map[string]int64{}
	for k, v := range counts {
		out.Counts[string(k)] = v
	}
	out.Paused, err = s.q.IsPaused(ctx)
	if err != nil {
		return out, err
	}
	alive, cause := s.control.Exists(ctx, "immich_bull:"+s.name+":consumer").Result()
	if cause != nil {
		return out, cause
	}
	out.WorkerOnline = alive > 0
	out.RunID, err = s.control.HGet(ctx, "immich_bull:"+s.name+":meta", "contentRunId").Result()
	if err != nil && err != redis.Nil {
		return out, err
	}
	out.Jobs = []domain.ContentIndexJob{}
	for _, state := range []bullmq.JobState{bullmq.StateFailed, bullmq.StateActive, bullmq.StateWaitingChildren} {
		jobs, e := s.q.Jobs(ctx, 0, 19, false, state)
		if e != nil {
			return out, e
		}
		for _, j := range jobs {
			raw := j.Progress.Raw()
			if !json.Valid([]byte(raw)) {
				raw = "null"
			}
			out.Jobs = append(out.Jobs, domain.ContentIndexJob{ID: j.ID, Phase: j.Name, State: string(state), Progress: json.RawMessage(raw), Failure: j.FailedReason, Attempts: j.AttemptsMade, QueuedAt: j.Timestamp, StartedAt: j.ProcessedOn, FinishedAt: j.FinishedOn})
			if len(out.Jobs) >= 20 {
				break
			}
		}
		if len(out.Jobs) >= 20 {
			break
		}
	}
	return out, nil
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
	// 只有显式人工重试才重新授予有界预算；自动重试仍为原三次，任务ID和依赖不变。
	return j.Retry(ctx, bullmq.JobState("failed"), &bullmq.RetryOptions{ResetAttemptsMade: true, ResetAttemptsStarted: true})
}

// Run 创建双并发原生消费者，Redis 全局上限防止多个副本放大磁盘争用。
// ctx 取消停止领取和处理；process 可被两个批次同时调用，必须隔离批次状态。
// 进程取消后作业留给 stalled 恢复；不清队列、不吞掉单文件失败、不启动全库扫描。
func (s *ContentIndexQueue) Run(ctx context.Context, process ContentIndexProcessor) error {
	return s.RunWithConcurrency(ctx, contentInventoryConcurrency, process)
}

// RunWithConcurrency 在ctx下以1到16批并发运行process，同时设置Redis全局上限。
// process的批次状态必须独立；取消沿用stalled恢复，不清理原任务或吞掉失败。
func (s *ContentIndexQueue) RunWithConcurrency(ctx context.Context, concurrency int, process ContentIndexProcessor) error {
	if concurrency < 1 || concurrency > 16 {
		return errors.New("Inventory concurrency must be between 1 and 16")
	}
	if s.ordered {
		// 有序节点内部并行文件，跨进程仍只允许一个 DAG 节点，不能叠加放大并发或打破类型屏障。
		concurrency = 1
	}
	if err := s.q.SetGlobalConcurrency(ctx, int64(concurrency)); err != nil {
		return err
	}
	// 心跳只由真实消费者写入，暂停不等于离线；崩溃后 30 秒自动失效，不把队列非空当作 worker 存活。
	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			write, cancel := context.WithTimeout(heartbeatCtx, 2*time.Second)
			_ = s.control.Set(write, "immich_bull:"+s.name+":consumer", time.Now().UnixMilli(), 30*time.Second).Err()
			cancel()
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	defer func() { stopHeartbeat(); <-heartbeatDone }()
	w, err := bullmq.NewWorker(s.name, func(ctx context.Context, j *bullmq.Job) (any, error) {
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
	}, &bullmq.WorkerOptions{Backend: s.backend, Name: "content-index-v1", Concurrency: concurrency, MaxStartedAttempts: 10})
	if err != nil {
		return err
	}
	defer w.Close()
	return w.Run(ctx)
}

// WakeDateInventory 在有序队列空闲时投递单个增量批次。成功释放固定 ID，失败保留供管理员重试。
// 不唤醒已暂停队列，不创建全库覆盖或封存节点。
func (s *ContentIndexQueue) WakeDateInventory(ctx context.Context, plan func(context.Context) ([]domain.ContentInventoryOrder, error)) error {
	if !s.ordered {
		return errors.New("ordered inventory required")
	}
	return s.WithControl(ctx, func(ctx context.Context) error {
		state, err := s.Overview(ctx)
		if err != nil || state.Paused {
			return err
		}
		for _, key := range []string{"active", "waiting", "paused", "delayed", "waiting-children"} {
			if state.Counts[key] > 0 {
				return nil
			}
		}
		const id = "date-refresh"
		if j, err := s.q.Job(ctx, id); err != nil || j != nil {
			return err
		}
		pending, err := plan(ctx)
		if err != nil || len(pending) == 0 {
			return err
		}
		_, err = s.q.Add(ctx, id, ContentIndexBatch{}, &bullmq.JobOptions{JobID: id, Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: bullmq.BackoffExponential, Delay: 5000}, RemoveOnComplete: bullmq.RemoveAll(), StackTraceLimit: bullmq.Int64(0)})
		return err
	})
}
