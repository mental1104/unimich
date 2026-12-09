package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"sort"
	"unicode/utf16"
)

// WorkerDatabaseBackup 保留原创建后清理的单业务边界；创建失败不运行保留策略。
type WorkerDatabaseBackup struct {
	runner ports.WorkerDatabaseBackupRunner
	config ports.WorkerDatabaseBackupConfig
	files  ports.WorkerDatabaseBackupRetention
}

// NewWorkerDatabaseBackup 借用 runner/config/files，不创建目录、备份或调度器。
func NewWorkerDatabaseBackup(runner ports.WorkerDatabaseBackupRunner, config ports.WorkerDatabaseBackupConfig, files ports.WorkerDatabaseBackupRetention) *WorkerDatabaseBackup {
	return &WorkerDatabaseBackup{runner, config, files}
}

// WorkerDatabaseBackupPolicy 在 ctx 下按 cached 读取共享配置；不另冻结保留数量或启停状态。
func (s *ServerInfo) WorkerDatabaseBackupPolicy(ctx context.Context, cached bool) (ports.WorkerDatabaseBackupPolicy, error) {
	cfg, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerDatabaseBackupPolicy{}, err
	}
	enabled, a := configValue(cfg, "backup", "database", "enabled").(bool)
	cron, b := configValue(cfg, "backup", "database", "cronExpression").(string)
	keep, c := configValue(cfg, "backup", "database", "keepLastAmount").(float64)
	if !a || !b || !c {
		return ports.WorkerDatabaseBackupPolicy{}, errors.New("invalid worker database backup configuration")
	}
	return ports.WorkerDatabaseBackupPolicy{Enabled: enabled, CronExpression: cron, KeepLastAmount: keep}, nil
}

// workerBackupUTF16Less 对新式名称中任意版本/数据库字段保留 JS sort UTF-16 顺序，不把 UTF-8 字节序当原规则。
func workerBackupUTF16Less(a, b string) bool {
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return len(x) < len(y)
}

// Cleanup 在 ctx 下强制刷新保留策略并按原 routine倒序slice+failed原目录顺序逐项unlink；失败保留已删除前缀。
func (s *WorkerDatabaseBackup) Cleanup(ctx context.Context) error {
	policy, err := s.config.WorkerDatabaseBackupPolicy(ctx, false)
	if err != nil {
		return err
	}
	names, err := s.files.DatabaseDumpNames(ctx)
	if err != nil {
		return err
	}
	routine, failed := []string{}, []string{}
	for _, name := range names {
		if domain.RoutineBackupName(name) {
			routine = append(routine, name)
		}
		if domain.FailedBackupName(name) {
			failed = append(failed, name)
		}
	}
	sort.SliceStable(routine, func(i, j int) bool { return workerBackupUTF16Less(routine[j], routine[i]) })
	start := math.Trunc(policy.KeepLastAmount)
	if math.IsNaN(start) {
		start = 0
	}
	if start < 0 {
		start += float64(len(routine))
	}
	if start < 0 {
		start = 0
	}
	if start > float64(len(routine)) {
		start = float64(len(routine))
	}
	remove := append(routine[int(start):], failed...)
	return s.files.DeleteDatabaseDumpFiles(ctx, remove)
}

// HandleWorkerJob 执行原 DatabaseBackup；仅UnsupportedPostgresError映射failed，其余错误交队列重试/JobError。
// ctx取消直接传播，不对已发布文件做回滚；清理失败同样保留本次成功创建的备份。
func (s *WorkerDatabaseBackup) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backupDatabase" || job.Name != "DatabaseBackup" {
		return "", errors.New("unsupported worker database backup job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := s.runner.RunWorkerDatabaseBackup(ctx); err != nil {
		var unsupported interface{ UnsupportedWorkerPostgres() bool }
		if errors.As(err, &unsupported) && unsupported.UnsupportedWorkerPostgres() {
			return domain.WorkerJobFailed, nil
		}
		return "", err
	}
	if err := s.Cleanup(ctx); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// WorkerDatabaseBackupLifecycle 保留原可选scheduler/jobs及42领导权决定的配置钩子，不隐式启动业务任务。
type WorkerDatabaseBackupLifecycle struct {
	leadership ports.WorkerDatabaseBackupLeadership
	schedule   ports.WorkerDatabaseBackupSchedule
	jobs       ports.WorkerDatabaseBackupJobs
	leader     bool
}

// NewWorkerDatabaseBackupLifecycle 借用所有资源；schedule/jobs任一为nil时沿原可选依赖语义跳过初始化。
func NewWorkerDatabaseBackupLifecycle(leadership ports.WorkerDatabaseBackupLeadership, schedule ports.WorkerDatabaseBackupSchedule, jobs ports.WorkerDatabaseBackupJobs) *WorkerDatabaseBackupLifecycle {
	return &WorkerDatabaseBackupLifecycle{leadership: leadership, schedule: schedule, jobs: jobs}
}

// Initialize 在角色ctx下只尝试一次原42锁；获锁才创建包含停用状态的cron，不立即执行备份。
func (s *WorkerDatabaseBackupLifecycle) Initialize(ctx context.Context, policy ports.WorkerDatabaseBackupPolicy) error {
	if s.schedule == nil || s.jobs == nil {
		return nil
	}
	leader, err := s.leadership.TryWorkerDatabaseBackupLeadership(ctx)
	if err != nil {
		return err
	}
	s.leader = leader
	if !leader {
		return nil
	}
	return s.schedule.ConfigureWorkerDatabaseBackup(ctx, policy.CronExpression, policy.Enabled, s.jobs.QueueWorkerDatabaseBackup)
}

// Update 在ctx下仅由本角色领导者应用原新配置；非领导或可选依赖缺失时不验证cron或争抢锁。
func (s *WorkerDatabaseBackupLifecycle) Update(ctx context.Context, policy ports.WorkerDatabaseBackupPolicy) error {
	if s.schedule == nil || s.jobs == nil || !s.leader {
		return nil
	}
	return s.schedule.ConfigureWorkerDatabaseBackup(ctx, policy.CronExpression, policy.Enabled, s.jobs.QueueWorkerDatabaseBackup)
}
