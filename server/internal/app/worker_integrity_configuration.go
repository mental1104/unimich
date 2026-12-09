package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/config"
)

// integrityConfiguration 拥有三个原完整性定时器及67领导锁；初始化不扫描文件或立即入队。
// 配置更新和关闭串行，定时回调仅使用自有生产端，不能在业务回调中反向获取mutex。
type integrityConfiguration struct {
	mutex                       sync.Mutex
	leadership                  *postgres.WorkerIntegrityLeadership
	jobs                        *jobqueue.WorkerIntegrityProducer
	clocks                      [3]*schedule.WorkerDatabaseBackupSchedule
	initialized, leader, closed bool
	closeErr                    error
}

// newIntegrityConfiguration 使用cfg的共享Redis配置并借用pool；返回资源须在pool关闭之前Close。
func newIntegrityConfiguration(cfg config.Config, pool *pgxpool.Pool) (*integrityConfiguration, error) {
	if pool == nil {
		return nil, errors.New("worker integrity pool required")
	}
	jobs, err := jobqueue.NewWorkerIntegrityProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	s := &integrityConfiguration{leadership: postgres.NewWorkerIntegrityLeadership(pool), jobs: jobs}
	for i := range s.clocks {
		s.clocks[i] = schedule.NewWorkerDatabaseBackupSchedule(time.Now)
	}
	return s, nil
}

// Initialize 在完整角色ctx下尝试一次67锁；非领导者不解析cron，之后更新不重新选举。
func (s *integrityConfiguration) Initialize(ctx context.Context, snapshot map[string]any) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.closed {
		return errors.New("worker integrity configuration closed")
	}
	if s.initialized {
		return nil
	}
	leader, err := s.leadership.Try(ctx)
	if err != nil {
		return err
	}
	s.initialized, s.leader = true, leader
	if !leader {
		return nil
	}
	return s.configure(ctx, snapshot)
}

// Update 直接应用原newConfig快照；ctx只控制本次更新，不取消原角色下已开始的入队。
func (s *integrityConfiguration) Update(ctx context.Context, snapshot map[string]any) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.closed {
		return errors.New("worker integrity configuration closed")
	}
	if !s.leader {
		return nil
	}
	return s.configure(ctx, snapshot)
}

// configure 在持有mutex且已获领导权时按原顺序更新三个计划；后项错误保留此前已经应用的更新。
// snapshot必须是既有schema校验后的配置，ctx初始化时必须属于完整角色生命周期。
func (s *integrityConfiguration) configure(ctx context.Context, snapshot map[string]any) error {
	checks, ok := snapshot["integrityChecks"].(map[string]any)
	if !ok {
		return errors.New("invalid worker integrity configuration")
	}
	for i, item := range []struct{ key, job string }{
		{"untrackedFiles", "IntegrityUntrackedFilesQueueAll"},
		{"missingFiles", "IntegrityMissingFilesQueueAll"},
		{"checksumFiles", "IntegrityChecksumFiles"},
	} {
		policy, ok := checks[item.key].(map[string]any)
		if !ok {
			return errors.New("invalid worker integrity schedule")
		}
		expression, _ := policy["cronExpression"].(string)
		enabled, _ := policy["enabled"].(bool)
		// 闭包保留本项原任务名，定时器只在实际到期时入队，不增加轮询。
		tick := func(roleCtx context.Context) error {
			return s.jobs.QueueWorkerIntegrity(roleCtx, item.job, json.RawMessage(`{}`))
		}
		if err := s.clocks[i].ConfigureWorkerDatabaseBackup(ctx, expression, enabled, tick); err != nil {
			return err
		}
	}
	return nil
}

// Close 先停止并等待三个计划的在途入队，再解锁67及释放生产端；幂等且不关闭借用pool。
func (s *integrityConfiguration) Close() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	for _, clock := range s.clocks {
		s.closeErr = errors.Join(s.closeErr, clock.Close())
	}
	s.closeErr = errors.Join(s.closeErr, s.leadership.Close(), s.jobs.Close())
	return s.closeErr
}
