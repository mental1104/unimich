package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"log/slog"
	"sync"
)

// WorkerIphoneFingerprintQueue 拥有独立队列、消费者和Redis连接，控制协议直接复用现有IphonePreparation，不重写旧API实现。
type WorkerIphoneFingerprintQueue struct {
	*IphonePreparation
	worker    *bullmq.Worker
	runDone   chan struct{}
	runError  error
	runCancel context.CancelFunc
	closeOnce sync.Once
	closeErr  error
	mutex     sync.Mutex
	backend   bullmq.BackendFactory
}

// NewWorkerIphoneFingerprintQueue 保留原job存留、attempts=1和stackTraceLimit=0；仅建句柄，不生产任务。
func NewWorkerIphoneFingerprintQueue(addr, user, password string, db int) (*WorkerIphoneFingerprintQueue, error) {
	client := newProducerRedisClient(addr, user, password, db, 4)
	backend := redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"})
	keep := new(bullmq.RemoveOnFinish)
	if err := json.Unmarshal([]byte("false"), keep); err != nil {
		client.Close()
		return nil, err
	}
	queue, err := bullmq.NewQueue(iphonePreparationName, &bullmq.QueueOptions{Backend: backend, SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: keep, RemoveOnFail: keep, StackTraceLimit: bullmq.Int64(0)}})
	if err != nil {
		client.Close()
		return nil, err
	}
	return &WorkerIphoneFingerprintQueue{IphonePreparation: &IphonePreparation{queue: queue, client: client}, backend: backend}, nil
}

// workerIphoneFingerprintJob 借用SDK作业，进度仍写真实Redis，不把消费结果转换为另一份内存状态。
type workerIphoneFingerprintJob struct{ job *bullmq.Job }

// WorkerIphoneFingerprintData 返回实际原始JSON，由业务按原安全整数约束校验。
func (j workerIphoneFingerprintJob) WorkerIphoneFingerprintData() json.RawMessage { return j.job.Data }

// UpdateWorkerIphoneFingerprintProgress 直接持久化原对象，保留部分成功、currentAssetId和安全失败码。
func (j workerIphoneFingerprintJob) UpdateWorkerIphoneFingerprintProgress(ctx context.Context, value ports.WorkerIphoneFingerprintProgress) error {
	return j.job.UpdateProgress(ctx, value)
}

// StartWorkerIphoneFingerprints 仅由microservices装配调用；全局和本地并发均为1，stalled最多恢复1次。
// completed通过同步非阻塞通知交给角色协调器；不能依赖可能丢事件的Events缓冲区完成接续。
func (s *WorkerIphoneFingerprintQueue) StartWorkerIphoneFingerprints(ctx context.Context, process func(context.Context, ports.WorkerIphoneFingerprintJob) (ports.WorkerIphoneFingerprintProgress, error), completed func()) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.worker != nil {
		return errors.New("fingerprint worker already started")
	}
	if err := s.queue.SetGlobalConcurrency(ctx, 1); err != nil {
		return err
	}
	stalled := 1
	worker, err := bullmq.NewWorker(iphonePreparationName, func(ctx context.Context, job *bullmq.Job) (any, error) {
		return process(ctx, workerIphoneFingerprintJob{job})
	}, &bullmq.WorkerOptions{Backend: s.backend, Concurrency: 1, MaxStalledCount: &stalled, OnEvent: func(event bullmq.Event) {
		if event.Type == bullmq.EventCompleted && completed != nil {
			completed()
		}
		if event.Type == bullmq.EventError {
			slog.Error("Fingerprint worker connection failed")
		}
	}})
	if err != nil {
		return err
	}
	s.worker = worker
	s.runDone = make(chan struct{})
	// 正常进程信号通过Close排空；只有维护故障通过Abort取消实际作业上下文。
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.runCancel = cancel
	go func() {
		defer close(s.runDone)
		err := worker.Run(runCtx)
		s.mutex.Lock()
		s.runError = err
		s.mutex.Unlock()
		if err != nil && !errors.Is(err, bullmq.ErrWorkerClosed) && runCtx.Err() == nil {
			slog.Error("Fingerprint worker stopped", "error", err)
		}
	}()
	return nil
}

// Done 返回实际消费者退出信号；未启动为nil，关闭信号不代表业务成功。
func (s *WorkerIphoneFingerprintQueue) Done() <-chan struct{} {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.runDone
}

// RunError 在Done关闭后读取真实消费循环结果；不以错误日志替代外层监督器的故障处理。
func (s *WorkerIphoneFingerprintQueue) RunError() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.runError
}

// Abort 用于租约故障，取消实际作业；调用方仍需等待Done及Close再释放数据库。
func (s *WorkerIphoneFingerprintQueue) Abort() {
	s.mutex.Lock()
	cancel := s.runCancel
	s.mutex.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Close 先等待真实消费者完成当前波次，再关闭队列及自己的client；不暂停或移除任何持久作业。
func (s *WorkerIphoneFingerprintQueue) Close() error {
	s.closeOnce.Do(func() {
		s.mutex.Lock()
		worker := s.worker
		done := s.runDone
		cancel := s.runCancel
		s.mutex.Unlock()
		if cancel != nil {
			defer cancel()
		}
		if worker != nil {
			s.closeErr = worker.Close()
			<-done
		}
		s.closeErr = errors.Join(s.closeErr, s.IphonePreparation.Close(), s.client.Close())
	})
	return s.closeErr
}

// workerIphoneFingerprintQueueContract 固定复用原控制面接口，不能另造不兼容的接续哈希或任务身份。
var _ ports.IphonePreparationQueue = (*WorkerIphoneFingerprintQueue)(nil)
