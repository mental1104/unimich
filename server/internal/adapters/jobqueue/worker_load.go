package jobqueue

import (
	"context"
	"errors"
	"log/slog"

	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerLoadQueues 拥有原视频负载门的照片计数及默认停用队列控制句柄，不消费或清理任务。
type WorkerLoadQueues struct {
	client *redis.Client
	queues map[string]*bullmq.Queue
}

// PauseMetadataBootstrap 对原元数据队列执行全局暂停，只由启动导入流程调用；不取消在途任务或清队列。
func (s *WorkerLoadQueues) PauseMetadataBootstrap(ctx context.Context) error {
	return s.queues["metadataExtraction"].Pause(ctx)
}

// ResumeMetadataBootstrap 在地理数据初始化成功后恢复原队列；失败流程保持原暂停状态供修复后重启。
func (s *WorkerLoadQueues) ResumeMetadataBootstrap(ctx context.Context) error {
	return s.queues["metadataExtraction"].Resume(ctx)
}

// NewWorkerLoadQueues 按原Redis地址/身份/库创建固定四队列句柄，部分失败回收本次资源。
func NewWorkerLoadQueues(addr, user, password string, db int) (*WorkerLoadQueues, error) {
	s := &WorkerLoadQueues{client: newProducerRedisClient(addr, user, password, db, 4), queues: map[string]*bullmq.Queue{}}
	for _, name := range []string{"metadataExtraction", "videoConversion", "storageTemplateMigration", "migration"} {
		q, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: s.client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
		if err != nil {
			return nil, errors.Join(err, s.Close())
		}
		s.queues[name] = q
	}
	return s, nil
}

// PauseDisabled 沿原启动策略暂停三个停用队列；单项Redis故障只记诊断，不创建相应消费者。
// ctx取消立即终止，不把应用暂停当作删除或重置历史积压。
func (s *WorkerLoadQueues) PauseDisabled(ctx context.Context) error {
	for _, name := range []string{"videoConversion", "storageTemplateMigration", "migration"} {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.queues[name].Pause(ctx); err != nil {
			slog.Error("Failed to pause disabled queue", "queue", name, "error", err)
		}
	}
	return ctx.Err()
}

// PhotoPending 在ctx下读取原照片active/waiting/delayed及旧paused列表；任一错误交原负载门回退。
func (s *WorkerLoadQueues) PhotoPending(ctx context.Context) (bool, error) {
	counts, err := s.queues["metadataExtraction"].JobCounts(ctx, bullmq.StateActive, bullmq.StateWaiting, bullmq.StateDelayed)
	if err != nil {
		return false, err
	}
	paused, err := s.client.LLen(ctx, "immich_bull:metadataExtraction:paused").Result()
	if err != nil {
		return false, err
	}
	return counts[bullmq.StateActive]+counts[bullmq.StateWaiting]+counts[bullmq.StateDelayed]+paused > 0, nil
}

// Close 仅关闭本次拥有的句柄/客户端，调用方先停止负载观察；不改变队列暂停或作业状态。
func (s *WorkerLoadQueues) Close() error {
	var result error
	for _, q := range s.queues {
		result = errors.Join(result, q.Close())
	}
	return errors.Join(result, s.client.Close())
}
