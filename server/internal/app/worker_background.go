package app

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/versioncheck"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// backgroundWorker 装配真实全部后台用例及共享配置；借用 pool/bus，不启动消费者或定时器。
// 资源关闭前由外层等待启动返回及所有任务结束；RunWorker 尚未开放此角色的生产接管。
type backgroundWorker struct {
	tasks            *application.WorkerBackgroundTasks
	handlers         application.BackgroundWorkerHandlers
	configuration    *application.ServerInfo
	jobs             *jobqueue.Background
	people           *storage.WorkerPersonFiles
	versionBootstrap *application.WorkerVersionBootstrap
	versionStore     *postgres.WorkerVersionStore
	versionSchedule  *schedule.WorkerVersionSchedule
	versionStartOnce sync.Once
	versionStartErr  error
	closeOnce        sync.Once
	closeErr         error
}

// newBackgroundWorker 使用 cfg 的同一媒体根、pool、bus、metrics 及 clock 组合真实 17 项用例。
// pool 至少三个连接供版本单例/历史锁及业务；叠加租约、HLS/记忆锁时需增加预算，完整并发角色至少六个。
// 构造本身不执行迁移或联网版本检查。
// 构造失败关闭已创建的目录句柄/生产者，不关闭借用资源或创建媒体目录。
func newBackgroundWorker(cfg config.Config, pool *pgxpool.Pool, bus *events.ConfigBus, metrics ports.WorkerJobEvents, clock func() time.Time) (worker *backgroundWorker, err error) {
	if pool == nil || pool.Config().MaxConns < 3 || bus == nil || metrics == nil || clock == nil {
		return nil, errors.New("background worker dependencies required")
	}
	people, err := storage.NewWorkerPersonFiles(cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	jobs, err := jobqueue.NewBackground(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		_ = people.Close()
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, jobs.Close(), people.Close())
		}
	}()
	users, err := storage.NewWorkerUserDirectories(cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	identity := postgres.NewIdentityStore(pool)
	var configFile ports.ServerConfigFile
	if cfg.ConfigFile != "" {
		configFile = storage.ServerConfigFile{Path: cfg.ConfigFile}
	}
	// 此共享 ServerInfo 只供 worker 配置读取，不暴露需要磁盘/工具版本端口的 API 方法。
	info, err := application.NewServerInfo(identity, nil, configFile, application.ServerEnvironment{MachineLearningEnabled: cfg.MachineLearningEnabled, MachineLearningURL: cfg.MachineLearningURL, SetupAllowed: cfg.SetupAllowed, BuildMetadata: cfg.BuildMetadata, LogLevel: cfg.LogLevel}, bus)
	if err != nil {
		return nil, err
	}
	rules, err := versioncheck.NewRules()
	if err != nil {
		return nil, err
	}
	versionCheck := application.NewWorkerVersionCheck(cfg.Environment, info, identity, versioncheck.NewSource(nil, ""), rules, bus, clock)
	handlers := application.BackgroundWorkerHandlers{
		Maintenance:     application.NewBackgroundMaintenance(identity, identity, clock),
		PersonCleanup:   application.NewPersonCleanup(identity, people),
		AuditCleanup:    application.NewAuditCleanup(identity),
		Trash:           application.NewWorkerTrash(identity, info, jobs, clock),
		AssetDelete:     application.NewWorkerAssetDeletion(identity, jobs, bus, clock),
		FileDelete:      application.NewWorkerFileDelete(storage.WorkerFiles{}),
		UserDeleteCheck: application.NewWorkerUserDeleteCheck(info, identity, jobs, clock),
		UserDelete:      application.NewWorkerUserDeletion(info, identity, users, bus, clock),
		HLSCleanup:      application.NewWorkerHLSCleanup(postgres.NewWorkerHLSStore(pool), storage.NewWorkerHLSDirectories(cfg.MediaLocation, cfg.HLSTempDir), clock),
		MemoryGenerate:  application.NewWorkerMemoryGenerate(postgres.NewWorkerMemoryStore(pool), clock, nil),
		VersionCheck:    versionCheck,
	}
	tasks, err := application.NewWorkerBackgroundTasks(handlers, metrics, postgres.NewWorkerJobAdmins(pool))
	if err != nil {
		return nil, err
	}
	versionStore := postgres.NewWorkerVersionStore(pool)
	versionSchedule := schedule.NewWorkerVersionSchedule(clock)
	bootstrap := application.NewWorkerVersionBootstrap("3.4.2", versionStore, versionCheck, rules, jobs, versionSchedule, rand.Float64)
	return &backgroundWorker{tasks: tasks, handlers: handlers, configuration: info, jobs: jobs, people: people, versionBootstrap: bootstrap, versionStore: versionStore, versionSchedule: versionSchedule}, nil
}

// StartVersion 在角色 ctx 下只执行一次原版本启动流程；ctx 必须覆盖整个角色，不能用短暂租约探针上下文。
// 首次检查/历史/调度使用真实已装配依赖；它不启动队列或替代其他初始化，错误交外层停止角色并回收。
func (w *backgroundWorker) StartVersion(ctx context.Context) error {
	w.versionStartOnce.Do(func() { w.versionStartErr = w.versionBootstrap.Bootstrap(ctx) })
	return w.versionStartErr
}

// Close 在外层等启动返回并停止全部任务后，先取消/收束 cron 再释放长期锁和自有资源。
// 不关闭共享 PG/事件总线，不发清队列或迁移命令。
func (w *backgroundWorker) Close() error {
	w.closeOnce.Do(func() {
		w.closeErr = errors.Join(w.versionSchedule.Close(), w.versionStore.Close(), w.jobs.Close(), w.people.Close())
	})
	return w.closeErr
}
