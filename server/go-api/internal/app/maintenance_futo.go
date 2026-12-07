package app

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/backup"
	"github.com/mental1104/immich/server/go-api/internal/adapters/buildinfo"
	"github.com/mental1104/immich/server/go-api/internal/adapters/events"
	"github.com/mental1104/immich/server/go-api/internal/adapters/futobackend"
	"github.com/mental1104/immich/server/go-api/internal/adapters/futoconnections"
	"github.com/mental1104/immich/server/go-api/internal/adapters/futorestic"
	"github.com/mental1104/immich/server/go-api/internal/adapters/futosession"
	"github.com/mental1104/immich/server/go-api/internal/adapters/futostate"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres"
	"github.com/mental1104/immich/server/go-api/internal/adapters/storage"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/config"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"github.com/mental1104/immich/server/go-api/internal/transport/httpapi"
	"github.com/mental1104/immich/server/go-api/internal/transport/socketio"
	"log/slog"
	"net/http"
	"path/filepath"
)

// maintenanceFutoRuntime 拥有原维护模块的 FUTO 执行器、时钟、提供方和独立通知通道，不启动正常身份/媒体 API。
// pool/files/maintenance 借用；Close 必须在外层数据库池关闭之前完成。
type maintenanceFutoRuntime struct {
	handlers httpapi.MaintenanceFuto
	socket   *socketio.Server
	state    *futostate.State
	provider *futobackend.Client
}

// Close 先停止真实任务/时钟，再关闭网络与模块锁；允许初始化部分失败后的资源回收。
func (s *maintenanceFutoRuntime) Close() {
	if s.handlers.Jobs != nil {
		s.handlers.Jobs.Close()
	}
	if s.handlers.Schedules != nil {
		s.handlers.Schedules.Close()
	}
	if s.provider != nil {
		s.provider.Close()
	}
	if s.socket != nil {
		s.socket.Close()
	}
	if s.state != nil {
		s.state.Close()
	}
}

// newMaintenanceFuto 在 ctx 下按原维护 profile 装配真实备份模块；初始化失败记录为 onboarding error，不假称 ready。
// cfg 不输出凭据；HTTP/Socket 只接受 maintenance JWT，Info 仅供数据库钩子读取配置，不开放正常 API。
func newMaintenanceFuto(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, store *postgres.IdentityStore, media *postgres.MediaStore, files *storage.MediaFiles, bus *events.ConfigBus, maintenance *application.Maintenance) (runtime *maintenanceFutoRuntime, err error) {
	runtime = &maintenanceFutoRuntime{}
	defer func() {
		if err != nil {
			runtime.Close()
		}
	}()
	// 后台共享租约由配套启动器持有；必须等真实线程退出后才初始化维护执行器和受理恢复。
	if e := store.WaitMicroservicesStopped(ctx); e != nil {
		return runtime, errors.New("background worker quiescence gate failed")
	}
	var configFile ports.ServerConfigFile
	if cfg.ConfigFile != "" {
		configFile = storage.ServerConfigFile{Path: cfg.ConfigFile}
	}
	info, e := application.NewServerInfo(store, files, configFile, application.ServerEnvironment{MachineLearningEnabled: cfg.MachineLearningEnabled, MachineLearningURL: cfg.MachineLearningURL, SetupAllowed: cfg.SetupAllowed, BuildMetadata: cfg.BuildMetadata, Versions: buildinfo.New(cfg.BuildData), LogLevel: cfg.LogLevel}, bus)
	if e != nil {
		return runtime, e
	}
	statePath := filepath.Join(cfg.MediaLocation, "backups", "yucca")
	runtime.state = futostate.New(pool, statePath, filepath.Join(cfg.MediaLocation, "restic-cache"))
	bootError := runtime.state.Initialize(ctx)
	discovery := futoconnections.New("")
	configuration := application.NewFutoConfiguration(store, discovery)
	if bootError == nil {
		bootError = configuration.Bootstrap(ctx)
	}
	runtime.socket, e = socketio.NewFuto(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, func(check context.Context, r *http.Request) (domain.Actor, error) {
		cookie, e := r.Cookie("immich_maintenance_token")
		if e != nil {
			_, e = maintenance.Login("")
		} else {
			_, e = maintenance.Login(cookie.Value)
		}
		return domain.Actor{User: domain.User{IsAdmin: e == nil}}, e
	})
	if e != nil {
		return runtime, e
	}
	runtime.provider = futobackend.New(ctx, store, discovery, cfg.OAuthExtraCA)
	tool := futorestic.New("/usr/local/bin/restic", filepath.Join(cfg.MediaLocation, "restic-cache"), store, discovery)
	backends := application.NewFutoBackends(store, runtime.provider, runtime.socket)
	repositories := application.NewFutoRepositories(ctx, store, runtime.provider, tool, runtime.socket)
	repositories.UseMaintenanceProfile()
	integrations := application.NewFutoIntegrations(store, media, info, cfg.MediaLocation, repositories, backends, tool, runtime.provider)
	integrations.UseMaintenanceProfile()
	bootstrap := application.NewFutoBootstrap()
	jobs := application.NewFutoJobs(ctx, store, repositories, integrations, tool, &storage.FutoJobLogFiles{StatePath: statePath}, runtime.socket, runtime.provider, runtime.state.HasLock, statePath, backup.NewFutoDump(pool.Config().ConnConfig, files, cfg.MediaLocation), &storage.FutoRestoreStateFiles{StatePath: statePath})
	runtime.handlers.Jobs = jobs
	repositories.SetJobCancellation(jobs.CancelRepository)
	support := application.NewFutoSupport(ctx, store, runtime.provider, &storage.FutoJobLogFiles{StatePath: statePath})
	jobs.SetSupport(support)
	schedules := application.NewFutoSchedules(ctx, store, config.FutoScheduleTimezone(), runtime.state.HasLock, jobs, runtime.provider)
	runtime.handlers.Schedules = schedules
	integrations.SetConfigurationDependencies(schedules, runtime.socket)
	if bootError == nil {
		bootError = schedules.Start(ctx)
	}
	if bootError == nil {
		bootError = jobs.Start(ctx)
	}
	bootstrap.Run(ctx, func(context.Context) error { return bootError })
	if bootError != nil {
		slog.Warn("Maintenance backup bootstrap incomplete")
	}
	// 维护模式的 restore-from-point 仍保留原真实数据库/模块重建钩子，不能因普通媒体 API 停止而降级为占位。
	restore := backup.NewPostgresRestore(pool.Config().ConnConfig, files, cfg.MediaLocation)
	jobs.SetRestorePointHooks(func(operationCtx context.Context, name string) error {
		operation, acquired, e := restore.AcquireRestore(operationCtx)
		if e != nil {
			return e
		}
		if !acquired {
			return errors.New("Database restore is already in progress")
		}
		defer operation.Close()
		return runtime.state.WithDatabaseRestore(operationCtx, func() error {
			return operation.Restore(operationCtx, name, func(string, float64) {})
		})
	}, func(operationCtx context.Context) error {
		bootstrap.Run(operationCtx, func(bootstrapCtx context.Context) error {
			if e := runtime.state.Reinitialize(bootstrapCtx); e != nil {
				return e
			}
			if e := configuration.Bootstrap(bootstrapCtx); e != nil {
				return e
			}
			if e := schedules.Reinitialize(bootstrapCtx); e != nil {
				return e
			}
			return jobs.Reinitialize(bootstrapCtx)
		})
		return nil
	})
	auth := application.NewFutoAuth(store, runtime.provider, nil, runtime.socket, runtime.provider, &futosession.Verifier{})
	auth.UseFixedExternalURL("https://my.immich.app")
	onboarding := application.NewFutoOnboarding(ctx, store, runtime.provider, bootstrap, jobs, support)
	bindFutoDevelopment(onboarding, cfg.Environment, runtime.state, bootstrap, configuration, schedules, jobs, integrations)
	runtime.handlers = httpapi.MaintenanceFuto{Jobs: jobs, Onboarding: onboarding, Filesystem: application.NewFutoFilesystem(&storage.FutoFilesystemFiles{}), Schedules: schedules, Repositories: repositories, Integrations: integrations, Backends: backends, Configuration: configuration, Authentication: auth}
	maintenance.SetRollbackJobs(jobs)
	return runtime, nil
}
