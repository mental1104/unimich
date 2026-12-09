package app

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"log/slog"
	"sync"
	"time"
)

// WorkerIphoneFingerprintsRuntime 独立装配原自定义指纹队列；仅microservices消费，API角色仅控制，不修改默认运行角色。
// pool借自角色；本对象拥有队列/消费者/5秒恢复计时器，关闭时不丢数据库结果或Redis接续意图。
type WorkerIphoneFingerprintsRuntime struct {
	Control   *application.IphonePreparation
	body      *application.WorkerIphoneFingerprints
	queue     *jobqueue.WorkerIphoneFingerprintQueue
	requested chan struct{}
	stop      chan struct{}
	done      chan struct{}
	workCtx   context.Context
	abort     context.CancelFunc
	closeOnce sync.Once
	closeErr  error
}

// NewWorkerIphoneFingerprintsRuntime 按原配置顺序初始化：未配库不创建句柄；已配库先拒绝非法1/2并发；microservices再设全局并发并恢复已授权接续。
// rawConcurrency为nil等价原环境未设置，显式空字符串仍非法；此入口不注册到共享runtime，集成时显式传入现有配置与角色。
func NewWorkerIphoneFingerprintsRuntime(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, role string, rawConcurrency *string) (*WorkerIphoneFingerprintsRuntime, error) {
	out := &WorkerIphoneFingerprintsRuntime{}
	out.Control = application.NewIphonePreparation(nil, nil, "", !cfg.IphoneBackup.UploadsPaused)
	library, err := cfg.IphoneBackup.Library()
	if err != nil {
		return nil, err
	}
	if library == nil {
		return out, nil
	}
	concurrency := 1
	if rawConcurrency != nil && *rawConcurrency != "1" {
		if *rawConcurrency != "2" {
			return nil, errors.New("Invalid iPhone fingerprint concurrency")
		}
		concurrency = 2
	}
	if pool == nil {
		return nil, errors.New("fingerprint database pool required")
	}
	queue, err := jobqueue.NewWorkerIphoneFingerprintQueue(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	store := postgres.NewWorkerIphoneFingerprintStore(pool, cfg.IphoneBackup)
	body, err := application.NewWorkerIphoneFingerprints(store, storage.WorkerIphoneFingerprintFiles{}, queue, cfg.IphoneBackup.Library, concurrency)
	if err != nil {
		return nil, errors.Join(err, queue.Close())
	}
	out.queue = queue
	out.body = body
	out.Control = application.NewIphonePreparation(store, queue, *library, !cfg.IphoneBackup.UploadsPaused)
	if role != "microservices" {
		return out, nil
	}
	out.requested = make(chan struct{}, 1)
	out.stop = make(chan struct{})
	out.done = make(chan struct{})
	out.workCtx, out.abort = context.WithCancel(context.WithoutCancel(ctx))
	if err = queue.StartWorkerIphoneFingerprints(ctx, body.RunBatch, out.RequestContinuation); err != nil {
		out.abort()
		return nil, errors.Join(err, queue.Close())
	}
	if err = body.ContinuePreparation(ctx); err != nil {
		body.Stop()
		out.abort()
		queue.Abort()
		return nil, errors.Join(err, queue.Close())
	}
	go out.coordinate()
	return out, nil
}

// RequestContinuation 合并重叠完成/巡检请求，协调中的新信号保留一轮；不在事件回调中阻塞Redis消费完成。
func (s *WorkerIphoneFingerprintsRuntime) RequestContinuation() {
	if s.requested == nil {
		return
	}
	select {
	case <-s.stop:
		return
	default:
	}
	select {
	case s.requested <- struct{}{}:
	default:
	}
}

// coordinate 仅原已配置microservices拥有5秒恢复timer；完成事件立即接续，timer用于丢事件/重启补偿，不强制批间冷却。
func (s *WorkerIphoneFingerprintsRuntime) coordinate() {
	defer close(s.done)
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-s.workCtx.Done():
			return
		case <-timer.C:
		case <-s.requested:
		}
		if err := s.body.ContinuePreparation(s.workCtx); err != nil && s.workCtx.Err() == nil {
			slog.Error("Fingerprint continuation failed")
		}
	}
}

// Run 监督已启动消费者；ctx取消正常排空，实际循环提前结束使整个角色失败而非继续报告ready。
// 未配置库或API角色不创建消费循环，等待ctx即可；返回前Close已收束协调和实际作业。
func (s *WorkerIphoneFingerprintsRuntime) Run(ctx context.Context) error {
	var done <-chan struct{}
	if s.queue != nil {
		done = s.queue.Done()
	}
	select {
	case <-ctx.Done():
		return s.Close()
	case <-done:
		if ctx.Err() != nil {
			return s.Close()
		}
		s.Abort()
		return errors.Join(errors.New("fingerprint worker stopped unexpectedly"), s.queue.RunError(), s.Close())
	}
}

// Abort 在维护租约失效时停止接续并取消查询及实际作业；不移除持久任务或篡改其终态。
// 必须再等待Run/Close，不能把已发送取消当作发布事务已结束。
func (s *WorkerIphoneFingerprintsRuntime) Abort() {
	if s.body != nil {
		s.body.Stop()
	}
	if s.abort != nil {
		s.abort()
	}
	if s.queue != nil {
		s.queue.Abort()
	}
}

// Progress 复用已验证API读状态语义；读取不启动或恢复任何后台批次。
func (s *WorkerIphoneFingerprintsRuntime) Progress(ctx context.Context) (domain.IphonePreparationProgress, error) {
	return s.Control.Progress(ctx)
}

// Command 复用原852锁、固定jobId与显式start/continue/pause/resume/retry语义，不自动替用户重试失败任务。
func (s *WorkerIphoneFingerprintsRuntime) Command(ctx context.Context, command string, limit int) (domain.IphonePreparationProgress, error) {
	return s.Control.Command(ctx, command, limit)
}

// Close 先标记stopping并排空协调，再等待消费者当前波次结束，最后回收自有资源；可重复关闭。
func (s *WorkerIphoneFingerprintsRuntime) Close() error {
	s.closeOnce.Do(func() {
		if s.abort != nil {
			defer s.abort()
		}
		if s.body == nil {
			return
		}
		s.body.Stop()
		if s.stop != nil {
			close(s.stop)
			<-s.done
		}
		s.closeErr = s.queue.Close()
	})
	return s.closeErr
}
