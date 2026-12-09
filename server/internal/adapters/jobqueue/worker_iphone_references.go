package jobqueue

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerIphoneReferencesQueue 复用已有引用生产连接，增加原四类批次、全局串行消费者及有界关闭。
type WorkerIphoneReferencesQueue struct {
	*WorkerMetadataReferenceProducer
	store interface {
		HasWorkerIphoneRedundantSnapshot(context.Context, string, string) (bool, error)
	}
	library   string
	mutex     sync.Mutex
	worker    *bullmq.Worker
	done      chan struct{}
	runErr    error
	closeOnce sync.Once
	closeErr  error
}

// NewWorkerIphoneReferencesQueue 只构造句柄；enabled=false不建连接，store仅用于cleanup能力升级的精确存在性判定。
func NewWorkerIphoneReferencesQueue(addr, user, password string, db int, enabled bool, library string, store interface {
	HasWorkerIphoneRedundantSnapshot(context.Context, string, string) (bool, error)
}) (*WorkerIphoneReferencesQueue, error) {
	base, err := NewWorkerMetadataReferenceProducer(addr, user, password, db, enabled)
	if err != nil {
		return nil, err
	}
	return &WorkerIphoneReferencesQueue{WorkerMetadataReferenceProducer: base, store: store, library: library}, nil
}

// WorkerIphoneReferencePaused 在ctx下读取原队列暂停状态，不在启动时自动resume。
func (q *WorkerIphoneReferencesQueue) WorkerIphoneReferencePaused(ctx context.Context) (bool, error) {
	if q.queue == nil {
		return false, errors.New("iPhone reference queue is disabled")
	}
	return q.queue.IsPaused(ctx)
}

// WorkerIphoneReferencePending 只计算wait/active/prioritized/delayed，保留completed/failed不占400预算。
func (q *WorkerIphoneReferencesQueue) WorkerIphoneReferencePending(ctx context.Context) (int64, error) {
	if q.queue == nil {
		return 0, errors.New("iPhone reference queue is disabled")
	}
	counts, err := q.queue.JobCounts(ctx, bullmq.StateWaiting, bullmq.StateActive, bullmq.StatePrioritized, bullmq.StateDelayed)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, count := range counts {
		total += count
	}
	return total, nil
}

// workerIphoneReferenceJobID 沿原版本和time/clip/stat签名拼接，不把私人路径或完整文件哈希放入键。
func workerIphoneReferenceJobID(data ports.WorkerIphoneReferenceJob) string {
	suffix := ""
	if data.Action == "match" {
		suffix = "time"
		if data.HasEmbedding != nil && *data.HasEmbedding {
			suffix = "clip"
		}
	} else if data.Action == "index" || data.Action == "refresh" {
		suffix = data.Signature
	}
	value := data.Action + "-" + data.ID + "-" + data.UpdateID
	if suffix != "" {
		value += "-" + suffix
	}
	return value
}

// workerIphoneReferenceGenerationValue 保留原nullish默认0；NaN新代次在payload中为null，但比较仍由调用方原值表达。
func workerIphoneReferenceGenerationValue(raw json.RawMessage) float64 {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var value float64
	if json.Unmarshal(raw, &value) != nil {
		return math.NaN()
	}
	return value
}

// QueueWorkerIphoneReferences 一次原addBulk保留400容量和短token锁；只重放允许的旧completed，失败及在途不动。
func (q *WorkerIphoneReferencesQueue) QueueWorkerIphoneReferences(ctx context.Context, items []ports.WorkerIphoneReferenceJob) (accepted int, result error) {
	if len(items) == 0 {
		return 0, nil
	}
	if q.queue == nil {
		return 0, errors.New("iPhone reference queue is disabled")
	}
	key := "immich_bull:fork-iphone-references:producer-admission"
	token := rand.Text()
	locked, err := q.client.SetNX(ctx, key, token, 60*time.Second).Result()
	if err != nil || !locked {
		return 0, err
	}
	defer func() {
		if err := q.client.Eval(ctx, "if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) else return 0 end", []string{key}, token).Err(); err != nil {
			result = err
		}
	}()
	pending, err := q.WorkerIphoneReferencePending(ctx)
	if err != nil {
		return 0, err
	}
	capacity := int64(400) - pending
	if capacity < 0 {
		capacity = 0
	}
	if capacity > int64(len(items)) {
		capacity = int64(len(items))
	}
	available := append([]ports.WorkerIphoneReferenceJob(nil), items[:int(capacity)]...)
	for i := range available {
		data := &available[i]
		format, cleanup := 3, 1
		if data.Action == "cleanup" {
			data.CleanupCapability = &cleanup
		} else {
			data.FormatCapability = &format
		}
		previous, err := q.queue.Job(ctx, workerIphoneReferenceJobID(*data))
		if err != nil {
			return 0, err
		}
		if previous == nil {
			continue
		}
		state, err := previous.State(ctx)
		if err != nil {
			return 0, err
		}
		if state != bullmq.StateCompleted {
			continue
		}
		var old ports.WorkerIphoneReferenceJob
		var outcome ports.WorkerIphoneReferenceOutcome
		if err = json.Unmarshal(previous.Data, &old); err != nil {
			return 0, err
		}
		if len(previous.ReturnValue) > 0 {
			if err = json.Unmarshal(previous.ReturnValue, &outcome); err != nil {
				return 0, err
			}
		}
		oldFormat, oldCleanup := 1, 0
		if old.FormatCapability != nil {
			oldFormat = *old.FormatCapability
		}
		if old.CleanupCapability != nil {
			oldCleanup = *old.CleanupCapability
		}
		indexAdvanced := data.Action == "match" && old.Action == "match" && (outcome.Status == "unmatched" || outcome.Status == "conflict") && workerIphoneReferenceGenerationValue(old.Generation) < workerIphoneReferenceGenerationValue(data.Generation)
		formatsAdvanced := data.Action != "cleanup" && outcome.Status == "unsupported" && oldFormat < 3
		cleanupAdvanced := false
		if data.Action == "cleanup" && old.Action == "cleanup" && (outcome.Status == "cleaned" || outcome.Status == "absent") && oldCleanup < 1 {
			if q.store == nil {
				return 0, errors.New("reference cleanup upgrade store missing")
			}
			cleanupAdvanced, err = q.store.HasWorkerIphoneRedundantSnapshot(ctx, data.ID, q.library)
			if err != nil {
				return 0, err
			}
		}
		if !indexAdvanced && !formatsAdvanced && !cleanupAdvanced {
			continue
		}
		if err = previous.UpdateData(ctx, *data); err != nil {
			return 0, err
		}
		if err = previous.Retry(ctx, bullmq.StateCompleted, nil); err != nil {
			state, stateErr := previous.State(ctx)
			if stateErr != nil {
				return 0, stateErr
			}
			if state != bullmq.StateWaiting && state != bullmq.StateActive && state != bullmq.StateCompleted {
				return 0, err
			}
		}
	}
	specs := make([]bullmq.JobSpec, 0, len(available))
	for _, data := range available {
		priority := int64(4)
		switch data.Action {
		case "match":
			priority = 1
		case "cleanup":
			priority = 2
		case "refresh":
			priority = 3
		}
		specs = append(specs, bullmq.JobSpec{Name: data.Action, Data: data, Opts: &bullmq.JobOptions{JobID: workerIphoneReferenceJobID(data), Priority: bullmq.Int64(priority)}})
	}
	if _, err = q.queue.AddBulk(ctx, specs); err != nil {
		return 0, err
	}
	return len(available), nil
}

// AdvanceWorkerIphoneReferenceGeneration 只在真实指纹提交后原子INCR，不把私人指纹存入Redis元数据。
func (q *WorkerIphoneReferencesQueue) AdvanceWorkerIphoneReferenceGeneration(ctx context.Context) error {
	if q.client == nil {
		return errors.New("iPhone reference queue is disabled")
	}
	return q.client.Incr(ctx, "immich_bull:fork-iphone-references:image-generation").Err()
}

// StartWorkerIphoneReferences 保留全局/本地并发1与maxStalledCount=1；消费结果是原安全status对象。
func (q *WorkerIphoneReferencesQueue) StartWorkerIphoneReferences(ctx context.Context, process func(context.Context, ports.WorkerIphoneReferenceJob) (ports.WorkerIphoneReferenceOutcome, error)) error {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	if q.queue == nil {
		return errors.New("iPhone reference queue is disabled")
	}
	if q.worker != nil {
		return errors.New("reference worker already started")
	}
	if err := q.queue.SetGlobalConcurrency(ctx, 1); err != nil {
		return err
	}
	stalled := 1
	worker, err := bullmq.NewWorker("fork-iphone-references", func(ctx context.Context, job *bullmq.Job) (any, error) {
		var data ports.WorkerIphoneReferenceJob
		if err := json.Unmarshal(job.Data, &data); err != nil {
			return nil, errors.New("REFERENCE_RECONCILIATION_FAILED")
		}
		return process(ctx, data)
	}, &bullmq.WorkerOptions{Backend: redisbackend.New(redisbackend.Options{Client: q.client, Prefix: "immich_bull"}), Concurrency: 1, MaxStalledCount: &stalled, OnEvent: func(event bullmq.Event) {
		if event.Type == bullmq.EventError {
			slog.Error("Reference worker connection failed")
		}
	}})
	if err != nil {
		return err
	}
	q.worker = worker
	q.done = make(chan struct{})
	go func() {
		defer close(q.done)
		// ctx由完整角色的故障取消域拥有；普通停机先Close等待在途，不取消这个域。
		err := worker.Run(ctx)
		q.mutex.Lock()
		q.runErr = err
		q.mutex.Unlock()
	}()
	return nil
}

// Done 返回实际消费者退出通知；尚未启动返回nil，调用方不能以取消信号代替实际退出。
func (q *WorkerIphoneReferencesQueue) Done() <-chan struct{} {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	return q.done
}

// RunError 在Done关闭后返回实际消费者结果，供角色监督器识别异常提前退出。
func (q *WorkerIphoneReferencesQueue) RunError() error {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	return q.runErr
}

// Close 等待当前有限任务完成，再关闭原生产资源；不清空、重试或恢复旧作业。
func (q *WorkerIphoneReferencesQueue) Close() error {
	q.closeOnce.Do(func() {
		q.mutex.Lock()
		worker, done := q.worker, q.done
		q.mutex.Unlock()
		if worker != nil {
			q.closeErr = worker.Close()
			<-done
		}
		q.closeErr = errors.Join(q.closeErr, q.WorkerMetadataReferenceProducer.Close())
	})
	return q.closeErr
}

var _ ports.WorkerIphoneReferenceQueue = (*WorkerIphoneReferencesQueue)(nil)
