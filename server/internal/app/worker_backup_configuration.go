package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// backupConfiguration 组合原42领导锁、backupDatabase调度与稳定去重生产端，不执行备份主体。
// 借用management创建的store并拥有其领导锁释放；必须先于management/pool关闭。
type backupConfiguration struct {
	lifecycle *application.WorkerDatabaseBackupLifecycle
	store     *postgres.WorkerDatabaseBackupStore
	schedule  *schedule.WorkerDatabaseBackupSchedule
	jobs      *jobqueue.WorkerDatabaseBackupProducer
	closeOnce sync.Once
	closeErr  error
}

// newBackupConfiguration 借用实际store，以cfg的同一Redis构造原生产端；不争锁、不建cron或立即备份。
func newBackupConfiguration(cfg config.Config, store *postgres.WorkerDatabaseBackupStore) (*backupConfiguration, error) {
	if store == nil {
		return nil, errors.New("backup configuration store required")
	}
	jobs, err := jobqueue.NewWorkerDatabaseBackupProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	clock := schedule.NewWorkerDatabaseBackupSchedule(time.Now)
	return &backupConfiguration{store: store, schedule: clock, jobs: jobs, lifecycle: application.NewWorkerDatabaseBackupLifecycle(store, clock, jobs)}, nil
}

// workerBackupEventPolicy 从原事件快照读取backup.database，不为远端事件额外读取数据库或覆盖共享缓存。
// 配置结构由既有schema校验；调度仅由领导者校验cron，保留非领导者不解析无效cron的边界。
func workerBackupEventPolicy(snapshot map[string]any) (ports.WorkerDatabaseBackupPolicy, error) {
	backup, ok := snapshot["backup"].(map[string]any)
	if !ok {
		return ports.WorkerDatabaseBackupPolicy{}, errors.New("invalid worker backup configuration")
	}
	database, ok := backup["database"].(map[string]any)
	if !ok {
		return ports.WorkerDatabaseBackupPolicy{}, errors.New("invalid worker database backup configuration")
	}
	enabled, _ := database["enabled"].(bool)
	cron, _ := database["cronExpression"].(string)
	keep, _ := database["keepLastAmount"].(float64)
	return ports.WorkerDatabaseBackupPolicy{Enabled: enabled, CronExpression: cron, KeepLastAmount: keep}, nil
}

// Initialize 在完整角色ctx下只尝试原42领导权，获锁才建立定时器；ctx不能是短暂配置请求或探针的context。
func (s *backupConfiguration) Initialize(ctx context.Context, snapshot map[string]any) error {
	policy, err := workerBackupEventPolicy(snapshot)
	if err != nil {
		return err
	}
	return s.lifecycle.Initialize(ctx, policy)
}

// Update 对已经初始化的角色应用原newConfig事件，不重新争锁或取消正在入队的旧tick。
func (s *backupConfiguration) Update(ctx context.Context, snapshot map[string]any) error {
	policy, err := workerBackupEventPolicy(snapshot)
	if err != nil {
		return err
	}
	return s.lifecycle.Update(ctx, policy)
}

// Close 先停止并等全部定时入队，再释放42锁和生产端；调用方先停止配置事件，不关闭借用pool。
func (s *backupConfiguration) Close() error {
	s.closeOnce.Do(func() { s.closeErr = errors.Join(s.schedule.Close(), s.store.Close(), s.jobs.Close()) })
	return s.closeErr
}
