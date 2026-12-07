package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// Background 向原 worker 的 backgroundTask 队列投递任务，生命周期由装配层关闭。
// 已验证普通 UserDelete 和 AssetEmptyTrash 清理链路，不能据此推断全部 BullMQ 6.4 语义兼容。
type Background struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewBackground 使用 addr、username、password、db 连接专用 Valkey，前缀与原服务保持一致。
// 不更新已有 worker 维护的元数据，返回可并发使用的生产者；不在构造时发起网络请求。
func NewBackground(addr, username, password string, db int) (*Background, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	q, e := bullmq.NewQueue("backgroundTask", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if e != nil {
		_ = client.Close()
		return nil, e
	}
	return &Background{queue: q, client: client}, nil
}

// DeleteUser 使用 ctx 投递 userID/force 的真实 UserDelete 任务，返回队列分配的任务 ID。
// Lua 脚本由官方 Go 库执行，不手写 Redis 列表或伪造任务完成状态。
func (b *Background) DeleteUser(ctx context.Context, userID string, force bool) (string, error) {
	job, e := addObserved(ctx, b.queue, "UserDelete", struct {
		ID    string `json:"id"`
		Force bool   `json:"force"`
	}{userID, force}, nil)
	if e != nil {
		return "", e
	}
	return job.ID, nil
}

// Close 回收本生产者拥有的 Redis 连接；调用者确保不再投递任务后执行。
func (b *Background) Close() error { return errors.Join(b.queue.Close(), b.client.Close()) }

// EmptyAssetTrash 在 ctx 下投递原 AssetEmptyTrash；不传入或伪造文件列表，保留原 worker 的删除规则。
func (b *Background) EmptyAssetTrash(ctx context.Context) (string, error) {
	job, e := addObserved(ctx, b.queue, "AssetEmptyTrash", struct{}{}, nil)
	if e != nil {
		return "", e
	}
	return job.ID, nil
}

// DeleteAssetFiles 在 ctx 下向原 backgroundTask 生产 FileDelete；paths 必须来自已授权的数据库记录。
// 不修改 Redis 原始列表，不假造 worker 完成状态；投递失败按原实现向调用方返回错误。
func (b *Background) DeleteAssetFiles(ctx context.Context, paths []string) error {
	_, e := addObserved(ctx, b.queue, "FileDelete", struct {
		Files []string `json:"files"`
	}{paths}, nil)
	return e
}
