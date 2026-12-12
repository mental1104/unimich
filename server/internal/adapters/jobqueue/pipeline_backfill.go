package jobqueue

import (
	"context"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// PipelineQueue 借用角色连接，遵守现有队列并发、暂停及完成移除策略。
func PipelineQueue(client *redis.Client, name string) (*bullmq.Queue, error) {
	return bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
}

func PipelineIdle(ctx context.Context, q *bullmq.Queue) (bool, error) {
	paused, err := q.IsPaused(ctx)
	if err != nil || paused {
		return false, err
	}
	counts, err := q.JobCounts(ctx, bullmq.StateActive, bullmq.StateWaiting, bullmq.StateDelayed, bullmq.StatePaused, bullmq.StatePrioritized)
	if err != nil {
		return false, err
	}
	for _, n := range counts {
		if n > 0 {
			return false, nil
		}
	}
	return true, nil
}
