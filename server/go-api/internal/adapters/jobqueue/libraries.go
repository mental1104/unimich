package jobqueue

import (
	"context"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// Libraries 只生产原 library 队列任务；扫描与 deleteOnDisk=false 仍由原 worker 执行。
type Libraries struct{ queue *bullmq.Queue }

// NewLibraries 用 addr/username/password/db 构造原前缀生产者，不修改 worker metadata。
func NewLibraries(addr, username, password string, db int) (*Libraries, error) {
	q, e := bullmq.NewQueue("library", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Addr: addr, Username: username, Password: password, DB: db, Prefix: "immich_bull", PoolSize: 4}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if e != nil {
		return nil, e
	}
	return &Libraries{queue: q}, nil
}

// ScanLibrary 在 ctx 下按源顺序为 id 投递两个独立任务；资产扫描保留原旧线名 LibraryScanAssetsQueueAll，第二步失败不撤销第一步。
func (s *Libraries) ScanLibrary(ctx context.Context, id string) error {
	for _, name := range []string{"LibrarySyncFilesQueueAll", "LibraryScanAssetsQueueAll"} {
		if _, e := addObserved(ctx, s.queue, name, struct {
			ID string `json:"id"`
		}{id}, nil); e != nil {
			return e
		}
	}
	return nil
}

// DeleteLibrary 在 ctx 下为 id 投递原删除任务，不直接写文件系统。
func (s *Libraries) DeleteLibrary(ctx context.Context, id string) error {
	_, e := addObserved(ctx, s.queue, "LibraryDelete", struct {
		ID string `json:"id"`
	}{id}, nil)
	return e
}

// Close 只释放本生产者连接，不清空、暂停或删除原队列。
func (s *Libraries) Close() error { return s.queue.Close() }
