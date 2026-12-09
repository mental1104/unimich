package app

import (
	"context"
	"errors"
	"sync"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// standardConsumers 拥有完整标准角色的18个允许消费队列，三个原禁用队列不创建消费者。
// 所有实例先本地暂停，完成bootstrap/config后才由ResumeWork开放；视频元数据另由负载门控制。
type standardConsumers struct {
	consumers   map[string]*jobqueue.Consumer
	order       []string
	concurrency *jobqueue.WorkerConcurrency
	closeOnce   sync.Once
	closeErr    error
}

// newStandardConsumers 绑定完整执行器process，构造全套原队列但不Run或取任务；失败回收前缀资源。
// ctx用于初始本地暂停，cfg只提供同一角色Redis参数；成功对象须由监督器Run并等待实际退出。
func newStandardConsumers(ctx context.Context, cfg config.Config, process ports.JobProcessor) (result *standardConsumers, err error) {
	if process == nil {
		return nil, errors.New("complete standard worker processor required")
	}
	w := &standardConsumers{consumers: map[string]*jobqueue.Consumer{}}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	for _, name := range domain.QueueNames() {
		switch name {
		case "videoConversion", "storageTemplateMigration", "migration":
			continue
		}
		consumer, createErr := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: cfg.RedisAddress, Username: cfg.RedisUsername, Password: cfg.RedisPassword, Database: cfg.RedisDB, Queue: name, Concurrency: 1, WaitForJobs: true}, process)
		if createErr != nil {
			return nil, createErr
		}
		w.consumers[name] = consumer
		w.order = append(w.order, name)
		if err = consumer.PauseLocal(ctx); err != nil {
			return nil, err
		}
	}
	w.concurrency = jobqueue.NewWorkerConcurrency(w.consumers)
	return w, nil
}

// ResumeWork 在ctx下开放已完成初始化的普通消费者；视频元数据维持原启动暂停，不能绕过CPU/I/O门。
// 部分失败不回滚已恢复前缀，调用方必须Abort并等待整个角色退出，不能宣称部分ready。
func (w *standardConsumers) ResumeWork(ctx context.Context) error {
	for _, name := range w.order {
		if name == "videoMetadataExtraction" {
			continue
		}
		if err := w.consumers[name].ResumeLocal(ctx); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Abort 在维护/数据库租约失效时立即取消全部在途任务；不确认、清空或删除原持久作业。
// 发送取消不等于退出，调用方仍需等待Run返回后才释放数据库租约和共享资源。
func (w *standardConsumers) Abort() {
	for _, name := range w.order {
		w.consumers[name].Abort()
	}
}

// Run 并行监督全套队列；正常ctx取消只停止取新任务并等待在途，任一意外退出立即Abort其余消费者。
// 返回前收齐全部实际退出结果，防止其中一队死亡后进程仍把不完整角色标为ready。
func (w *standardConsumers) Run(ctx context.Context) error {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	defer w.Close()
	type outcome struct {
		name string
		err  error
	}
	done := make(chan outcome, len(w.order))
	for _, name := range w.order {
		consumer := w.consumers[name]
		go func() { done <- outcome{name, consumer.Run(child)} }()
	}
	var result error
	for range w.order {
		item := <-done
		if ctx.Err() == nil && child.Err() == nil {
			if item.err == nil {
				item.err = errors.New("standard worker consumer stopped unexpectedly: " + item.name)
			}
			result = errors.Join(result, item.err)
			w.Abort()
			cancel()
		} else if item.err != nil && !errors.Is(item.err, context.Canceled) {
			result = errors.Join(result, item.err)
		}
	}
	return result
}

// Close 用于未启动构造失败或已全部退出后的资源回收；运行中必须通过ctx/Abort及Run等待，避免串行等待死锁。
// 关闭幂等，逆序收集全部错误，不操作管理员全局暂停或持久任务。
func (w *standardConsumers) Close() error {
	w.closeOnce.Do(func() {
		for i := len(w.order) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.consumers[w.order[i]].Close())
		}
	})
	return w.closeErr
}
