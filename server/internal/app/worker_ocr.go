package app

import (
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"sync"
	"time"
)

// ocrWorker 装配两个真实主体、原工作流事件及阶段/指标，借用角色共享资源，仅拥有生产者。
// 构造不会消费现有任务；调用者负责先停止消费者，再关闭本对象和共享模型/数据库。
type ocrWorker struct {
	tasks     *application.WorkerOCRTasks
	body      *application.WorkerOCR
	jobs      *jobqueue.WorkerOCRProducer
	closeOnce sync.Once
	closeErr  error
}

// newOCRWorker 按 cfg 的 Redis/用户配置借用 pool、policy、model、metrics 和 clock；不启动模型健康检查。
// model 必须已由共享配置生命周期初始化，失败时仅回收本轮生产者，不关闭借用资源。
func newOCRWorker(cfg config.Config, pool *pgxpool.Pool, policy ports.WorkerOCRConfig, model ports.WorkerOCRModel, metrics ports.WorkerJobEvents, clock func() time.Time) (*ocrWorker, error) {
	if pool == nil || policy == nil || model == nil || metrics == nil || clock == nil {
		return nil, errors.New("OCR worker dependencies required")
	}
	jobs, err := jobqueue.NewWorkerOCRProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	identity := postgres.NewIdentityStore(pool)
	events := application.NewWorkerOCRWorkflowEvents(postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup), jobs)
	body := application.NewWorkerOCR(identity, policy, model, jobs, events, clock)
	tasks, err := application.NewWorkerOCRTasks(body, identity, metrics, postgres.NewWorkerJobAdmins(pool))
	if err != nil {
		return nil, errors.Join(err, jobs.Close())
	}
	return &ocrWorker{tasks: tasks, body: body, jobs: jobs}, nil
}

// Close 在消费者已排空后回收自有队列连接，可重复调用；不暂停队列或关闭共享模型、数据库和配置。
func (s *ocrWorker) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.jobs.Close() })
	return s.closeErr
}
