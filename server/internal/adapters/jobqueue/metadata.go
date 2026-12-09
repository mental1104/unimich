package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// Metadata 向原 metadataExtraction 队列投递已记账任务，不改变 worker 的队列 metadata。
type Metadata struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewMetadata 以 addr/username/password/db 构造生产者，遵守原前缀、单次尝试和完成移除策略。
func NewMetadata(addr, username, password string, db int) (*Metadata, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	q, e := bullmq.NewQueue("metadataExtraction", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if e != nil {
		_ = client.Close()
		return nil, e
	}
	return &Metadata{queue: q, client: client}, nil
}

// ExtractMetadata 在 ctx 下投递 id 的上传任务；assetType 为 VIDEO 时使用原优先级 2，否则为 1。
func (s *Metadata) ExtractMetadata(ctx context.Context, id, assetType string) (string, error) {
	priority := int64(1)
	if assetType == "VIDEO" {
		priority = 2
	}
	job, e := addObserved(ctx, s.queue, "AssetExtractMetadata", struct {
		ID        string `json:"id"`
		Source    string `json:"source"`
		AssetType string `json:"assetType"`
	}{id, "upload", assetType}, &bullmq.JobOptions{JobID: id, Priority: bullmq.Int64(priority)})
	if e != nil {
		return "", e
	}
	return job.ID, nil
}

// Close 回收生产者的 Valkey 连接；不暂停或清空原 worker 的队列。
func (s *Metadata) Close() error { return errors.Join(s.queue.Close(), s.client.Close()) }
