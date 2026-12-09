package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"sync"
	"time"
)

// duplicateWorker 借用共享 pool/config/metrics/probes，拥有重复检测生产者；构造不会消费现有队列。
type duplicateWorker struct {
	tasks     *application.WorkerDuplicateTasks
	body      *application.WorkerDuplicates
	jobs      *jobqueue.DuplicateDetection
	closeOnce sync.Once
	closeErr  error
}

// newDuplicateWorker 按 cfg 装配真实业务和生命周期；probes 从当前索引状态读取，clock 只供业务时间。
// 调用者先停止并等待消费者，再 Close；失败仅回收本轮创建的资源，不关闭借用资源。
func newDuplicateWorker(cfg config.Config, pool *pgxpool.Pool, policy ports.WorkerDuplicateConfig, metrics ports.WorkerJobEvents, probes func() int, clock func() time.Time) (*duplicateWorker, error) {
	if pool == nil || policy == nil || metrics == nil || probes == nil || clock == nil {
		return nil, errors.New("duplicate worker dependencies required")
	}
	store, err := postgres.NewWorkerDuplicateStore(pool, probes)
	if err != nil {
		return nil, err
	}
	jobs, err := jobqueue.NewDuplicateDetection(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	body := application.NewWorkerDuplicates(store, policy, jobs, clock, workerDuplicateUUID)
	tasks, err := application.NewWorkerDuplicateTasks(body, postgres.NewIdentityStore(pool), metrics, postgres.NewWorkerJobAdmins(pool))
	if err != nil {
		return nil, errors.Join(err, jobs.Close())
	}
	return &duplicateWorker{tasks: tasks, body: body, jobs: jobs}, nil
}

// workerDuplicateUUID 返回加密随机 RFC 4122 v4 分组 ID；随机源失败直接传播，不复用旧资产 ID。
func workerDuplicateUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:]), nil
}

// Close 等任务退出后回收生产者，可重复调用；不清空队列，也不关闭 pool 或共享配置。
func (s *duplicateWorker) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.jobs.Close() })
	return s.closeErr
}
