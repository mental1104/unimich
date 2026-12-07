package jobqueue

import (
	"context"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// Sidecar 保留原 sidecar 队列和 SidecarWrite 任务，不写 Redis 内部结构或用户媒体文件。
type Sidecar struct{ queue *bullmq.Queue }

// NewSidecar 用 addr/username/password/db 构造原队列生产者，不更改 worker 元数据或已有任务。
func NewSidecar(addr, username, password string, db int) (*Sidecar, error) {
	q, e := bullmq.NewQueue("sidecar", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Addr: addr, Username: username, Password: password, DB: db, Prefix: "immich_bull", PoolSize: 4}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if e != nil {
		return nil, e
	}
	return &Sidecar{queue: q}, nil
}

// WriteSidecar 在 ctx 下为 id 投递原无去重键 SidecarWrite，返回任务 ID；不伪造锁释放或处理完成。
func (s *Sidecar) WriteSidecar(ctx context.Context, id string) (string, error) {
	job, e := addObserved(ctx, s.queue, "SidecarWrite", struct {
		ID string `json:"id"`
	}{ID: id}, nil)
	if e != nil {
		return "", e
	}
	return job.ID, nil
}

// Close 释放本生产者连接，不暂停、清空或关闭 worker 队列。
func (s *Sidecar) Close() error { return s.queue.Close() }
