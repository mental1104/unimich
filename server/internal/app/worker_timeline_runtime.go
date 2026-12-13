package app

import (
	"context"
	"encoding/hex"
	"errors"
	"github.com/mental1104/immich/server/internal/history"
	"io"
	"sync"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// workerTimelineRuntime 拥有日期冻结队列与发现器；Dates由元数据事件借用，pool/Redis由完整角色拥有。
// 正常停止先等待发现器，再关闭消费者并等待原子发布，Abort才取消在途工作。
type workerTimelineRuntime struct {
	Dates     *application.TimelineDates
	body      *application.WorkerTimelineDate
	audit     func(context.Context)
	queue     *jobqueue.TimelineDates
	consumer  *jobqueue.WorkerTimelineConsumer
	objects   io.Closer
	files     *storage.MediaFiles
	force     context.Context
	abort     context.CancelFunc
	started   atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// newWorkerTimelineRuntime 在ctx下注册原激活时刻和全局并发，不扫描或消费任务。
// enabled沿原环境开关；exifTool是镜像内绝对工具路径，backupRoot空时保留原恢复目录。
// 借用pool/client，构造失败仅清理本次资源；返回对象须在元数据任务退出后Close。
func newWorkerTimelineRuntime(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, client *redis.Client, enabled bool, exifTool, backupRoot string) (result *workerTimelineRuntime, err error) {
	if pool == nil || client == nil {
		return nil, errors.New("timeline runtime shared resources required")
	}
	force, abort := context.WithCancel(context.WithoutCancel(ctx))
	w := &workerTimelineRuntime{force: force, abort: abort}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	w.queue, err = jobqueue.NewTimelineDates(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, client, enabled)
	if err != nil {
		return nil, err
	}
	media := postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup)
	w.Dates = application.NewTimelineDates(force, media, w.queue)
	if !enabled {
		return w, nil
	}
	w.files, err = storage.NewMediaFiles(cfg.MediaLocation, media)
	if err != nil {
		return nil, err
	}
	w.objects, err = useWorkerContentReader(ctx, pool, w.files, cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	files, err := storage.NewWorkerTimelineFiles(w.files, exifTool)
	if err != nil {
		return nil, err
	}
	store := postgres.NewWorkerTimelineStore(pool)
	if root := cfg.IphoneBackup.SnapshotRoot; root != "" {
		store.ReadSnapshot = func(ctx context.Context, id, path string, sum []byte) ([]byte, error) {
			if err := application.ValidateTimelineSnapshot(path, root, id, sum); err != nil {
				return nil, err
			}
			return (storage.WorkerIphoneReferenceServiceFiles{}).ReadWorkerIphoneReferenceSnapshot(ctx, root, path, hex.EncodeToString(sum))
		}
	}
	w.audit = func(ctx context.Context) { w.auditDates(ctx, store, files) }
	body := application.NewWorkerTimelineDate(store, files, w.queue, backupRoot)
	w.body = body
	// 自定义队列维护自己的日期账本，不能再次包进标准任务执行器。
	process := func(ctx context.Context, job ports.QueuedJob) error {
		_, err := body.HandleWorkerJob(history.WithID(ctx, job.ID), job)
		return err
	}
	w.consumer, err = jobqueue.NewWorkerTimelineConsumer(ctx, w.queue, jobqueue.ConsumerOptions{Address: cfg.RedisAddress, Username: cfg.RedisUsername, Password: cfg.RedisPassword, Database: cfg.RedisDB}, process)
	if err != nil {
		return nil, err
	}
	return w, nil
}

// Run 启动一次立即/5秒发现与原四并发消费者；ctx正常取消只停新工作，返回前等待实际发布结束。
// 任一消费者意外退出均返回错误供完整角色监督，停用配置不创建timer或消费者。
func (w *workerTimelineRuntime) Run(ctx context.Context) error {
	if !w.started.CompareAndSwap(false, true) {
		return errors.New("timeline runtime already started")
	}
	if w.consumer == nil {
		select {
		case <-ctx.Done():
		case <-w.force.Done():
		}
		return nil
	}
	discoveryCtx, stopDiscovery := context.WithCancel(ctx)
	defer stopDiscovery()
	discoveryDone := make(chan error, 1)
	go func() {
		var audits sync.WaitGroup
		if w.audit != nil {
			audits.Add(1)
			go func() { defer audits.Done(); w.audit(discoveryCtx) }()
		}
		err := w.Dates.RunWorkerTimelineDiscovery(discoveryCtx)
		stopDiscovery()
		audits.Wait()
		discoveryDone <- err
	}()
	consumerCtx, stopConsumer := context.WithCancel(context.WithoutCancel(ctx))
	defer stopConsumer()
	done := make(chan error, 1)
	go func() { done <- w.consumer.Run(consumerCtx) }()
	select {
	case <-ctx.Done():
		stopDiscovery()
		discoveryErr := <-discoveryDone
		stopConsumer()
		return errors.Join(discoveryErr, <-done)
	case <-w.force.Done():
		stopDiscovery()
		stopConsumer()
		return errors.Join(<-discoveryDone, <-done)
	case err := <-done:
		stopDiscovery()
		if err == nil && ctx.Err() == nil && w.force.Err() == nil {
			err = errors.New("timeline consumer stopped unexpectedly")
		}
		return errors.Join(err, <-discoveryDone)
	}
}

// Abort 用于维护门或租约故障；取消发现查询与实际处理器，不清除队列、账本或恢复文件。
// 调用方仍须等待Run返回，不能在发送取消后立即释放数据库连接。
func (w *workerTimelineRuntime) Abort() {
	w.abort()
	if w.consumer != nil {
		w.consumer.Abort()
	}
}

// Close 用于构造失败或Run及元数据事件已全部退出后的逆序回收，不关闭借用pool/Redis。
func (w *workerTimelineRuntime) Close() error {
	w.closeOnce.Do(func() {
		w.abort()
		if w.Dates != nil {
			w.Dates.Close()
		}
		if w.consumer != nil {
			w.closeErr = errors.Join(w.closeErr, w.consumer.Close())
		}
		if w.objects != nil {
			w.closeErr = errors.Join(w.closeErr, w.objects.Close())
		}
		if w.files != nil {
			w.closeErr = errors.Join(w.closeErr, w.files.Close())
		}
		if w.queue != nil {
			w.closeErr = errors.Join(w.closeErr, w.queue.Close())
		}
	})
	return w.closeErr
}
