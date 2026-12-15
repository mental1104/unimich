package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/backup"
	"github.com/mental1104/immich/server/internal/adapters/buildinfo"
	contentstorage "github.com/mental1104/immich/server/internal/adapters/content"
	"github.com/mental1104/immich/server/internal/adapters/email"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/futobackend"
	"github.com/mental1104/immich/server/internal/adapters/futoconnections"
	"github.com/mental1104/immich/server/internal/adapters/futorestic"
	"github.com/mental1104/immich/server/internal/adapters/futosession"
	"github.com/mental1104/immich/server/internal/adapters/futostate"
	geodatafiles "github.com/mental1104/immich/server/internal/adapters/geodata"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	licensecrypto "github.com/mental1104/immich/server/internal/adapters/license"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	oidcprovider "github.com/mental1104/immich/server/internal/adapters/oidc"
	"github.com/mental1104/immich/server/internal/adapters/panorama"
	"github.com/mental1104/immich/server/internal/adapters/photocodex"
	"github.com/mental1104/immich/server/internal/adapters/photoedit"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/searchunicode"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/useragent"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/mental1104/immich/server/internal/transport/httpapi"
	"github.com/mental1104/immich/server/internal/transport/socketio"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// errMaintenanceRestart 是服务代重建的内部哨兵，不作为公开协议错误或进程失败记录。
var errMaintenanceRestart = errors.New("maintenance service restart")

// Run 根据 cfg 装配真实 PostgreSQL、身份/维护用例和 HTTP 服务；ctx 取消后停止接收并等待请求退出。
// 返回启动或运行错误；模式切换先完整关闭旧代再重建，不执行迁移、不启动或代理 TypeScript API。
func Run(ctx context.Context, cfg config.Config) error {
	for {
		err := runOnce(ctx, cfg, false)
		if errors.Is(err, errMaintenanceRestart) {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		return err
	}
}

// RunHealthProbe 只为恢复后内部检查启动回环普通 API，禁用暂停自动恢复；不修改维护记录或启动迁移。
func RunHealthProbe(ctx context.Context, cfg config.Config) error {
	cfg.Address = "127.0.0.1:33001"
	cfg.PipelineAutoResume = false
	return runOnce(ctx, cfg, true)
}

// runOnce 拥有一代服务的连接和句柄；ctx 结束退出，模式切换优雅关闭后返回监督循环。
func runOnce(ctx context.Context, cfg config.Config, probe bool) error {
	restart := make(chan struct{})
	var restartOnce sync.Once
	// requestRestart 可由 HTTP 或原 Redis 事件并发调用，通道只由本代 once 关闭。
	requestRestart := func() { restartOnce.Do(func() { close(restart) }) }
	pg, err := pgxpool.ParseConfig("")
	if err != nil {
		return errors.New("invalid database defaults")
	}
	pg.ConnConfig.Tracer = observability.QueryTracer{}
	pg.ConnConfig.Host = cfg.DBHost
	pg.ConnConfig.Port = cfg.DBPort
	pg.ConnConfig.User = cfg.DBUser
	pg.ConnConfig.Password = cfg.DBPassword
	pg.ConnConfig.Database = cfg.DBName
	pg.ConnConfig.TLSConfig = nil
	pg.ConnConfig.Fallbacks = nil
	pg.MaxConns = 4
	pg.ConnConfig.ConnectTimeout = 10 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, pg)
	if err != nil {
		return errors.New("database pool setup failed")
	}
	defer pool.Close()
	start, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = pool.Ping(start); err != nil {
		return errors.New("database connection failed")
	}
	store := postgres.NewIdentityStore(pool)
	// 原 worker 负责既有迁移；API 等身份表可查询后才监听，避免新库初始化期间把半就绪当健康。
	for {
		if _, err = store.HasAdmin(start); err == nil {
			break
		}
		select {
		case <-start.Done():
			return errors.New("database schema not ready")
		case <-time.After(250 * time.Millisecond):
		}
	}
	mediaStore, err := postgres.NewMediaStore(ctx, pool, cfg.IphoneBackup)
	if err != nil {
		return errors.New("media lock pool setup failed")
	}
	defer mediaStore.Close()
	files, err := storage.NewMediaFiles(cfg.MediaLocation, mediaStore)
	if err != nil {
		return errors.New("media root unavailable")
	}
	defer files.Close()
	contentCatalog, err := postgres.NewUploadContentCatalog(ctx, pool)
	if err != nil {
		return errors.New("content lock pool setup failed")
	}
	defer contentCatalog.Close()
	var contentSchema bool
	if err = pool.QueryRow(ctx, `SELECT to_regclass('public.fork_content_object') IS NOT NULL`).Scan(&contentSchema); err != nil {
		return errors.New("Content schema check failed")
	}
	if os.Getenv("IMMICH_FORK_CONTENT_STORAGE_ENABLED") == "true" && !contentSchema {
		deadline := time.NewTimer(30 * time.Second)
		defer deadline.Stop()
		for !contentSchema {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-deadline.C:
				return errors.New("Content migration required")
			case <-time.After(250 * time.Millisecond):
			}
			if err = pool.QueryRow(ctx, `SELECT to_regclass('public.fork_content_object') IS NOT NULL`).Scan(&contentSchema); err != nil {
				return errors.New("Content schema unavailable")
			}
		}
	}
	var contentObjects *storage.ContentFiles
	if contentSchema {
		location := filepath.Join(cfg.MediaLocation, "fork-content")
		if err = os.MkdirAll(location, 0750); err != nil {
			return errors.New("Content root unavailable")
		}
		contentObjects, err = storage.NewContentFiles(location)
		if err != nil {
			return err
		}
		defer contentObjects.Close()
		files.UseContentReader(contentCatalog, contentObjects)
		if !probe {
			defer startContentCollection(ctx, contentCatalog, contentObjects)()
		}
	}
	if os.Getenv("IMMICH_FORK_CONTENT_STORAGE_ENABLED") == "true" && !contentSchema {
		return errors.New("Content migration required")
	}
	configBus, err := events.NewConfigBus(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return errors.New("configuration event bus setup failed")
	}
	defer configBus.Close()
	// 普通与维护模式均读取原日志设置；失败保留启动默认值，不能让观测阻断恢复 API。
	var loggingRaw []byte
	if cfg.ConfigFile != "" {
		loggingRaw, _ = (storage.ServerConfigFile{Path: cfg.ConfigFile}).ReadServerConfig(ctx)
	} else {
		loggingRaw, _ = store.ServerMetadata(ctx, "system-config")
	}
	var loggingConfig map[string]any
	if len(loggingRaw) == 0 || json.Unmarshal(loggingRaw, &loggingConfig) == nil {
		observability.ApplyConfiguration(loggingConfig, cfg.LogLevel)
	}
	configBus.SetLoggingUpdate(func(effective map[string]any) { observability.ApplyConfiguration(effective, cfg.LogLevel) })
	maintenance, err := application.NewMaintenance(ctx, store, files, configBus, requestRestart, cfg.SetupAllowed, backup.NewPostgresRestore(pool.Config().ConnConfig, files, cfg.MediaLocation), probe)
	if err != nil {
		return errors.New("maintenance state initialization failed")
	}
	defer maintenance.Close()
	webFiles, err := storage.NewWebFiles(filepath.Join(cfg.BuildData, "www"))
	if err != nil {
		return errors.New("public web root unavailable")
	}
	defer webFiles.Close()
	if maintenance.Active() {
		futo, err := newMaintenanceFuto(ctx, cfg, pool, store, mediaStore, files, configBus, maintenance)
		if err != nil {
			return err
		}
		defer func() { maintenance.Close(); futo.Close() }()
		stopLockMonitor := futo.state.Monitor(ctx, requestRestart)
		defer stopLockMonitor()
		realtime, err := socketio.NewMaintenance(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, maintenance, requestRestart)
		if err != nil {
			return err
		}
		defer realtime.Close()
		api := httpapi.NewMaintenance(maintenance, application.NewDatabaseBackups(files), futo.handlers)
		maintenance.Resume()
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/futo-backups/socket.io" || strings.HasPrefix(r.URL.Path, "/api/futo-backups/socket.io/") {
				futo.socket.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/api/socket.io" || strings.HasPrefix(r.URL.Path, "/api/socket.io/") {
				realtime.ServeHTTP(w, r)
				return
			}
			api.ServeHTTP(w, r)
		})
		web, err := httpapi.NewWeb(webFiles, nil, true, cfg.Environment, handler)
		if err != nil {
			return err
		}
		return serveAPI(ctx, cfg, web, restart)
	}
	// 与原 worker bootstrap 保持一致；恢复健康探针是持锁恢复流程的内部检查，必须跳过自己的 621 锁。
	if !probe {
		if err = store.WaitMaintenanceComplete(ctx); err != nil {
			return errors.New("maintenance operation gate failed")
		}
	}
	jobs, err := jobqueue.NewBackground(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return errors.New("queue configuration failed")
	}
	defer jobs.Close()
	manualProducer, err := jobqueue.NewManualJobs(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, jobs)
	if err != nil {
		return errors.New("manual job queue configuration failed")
	}
	defer manualProducer.Close()
	iphoneLibrary := ""
	if !probe {
		library, e := cfg.IphoneBackup.Library()
		if e != nil {
			return e
		}
		if library != nil {
			iphoneLibrary = *library
			concurrency, set := os.LookupEnv("IMMICH_FORK_IPHONE_BACKUP_CONCURRENCY")
			if set && concurrency != "1" && concurrency != "2" {
				return errors.New("Invalid iPhone fingerprint concurrency")
			}
		}
	}
	iphoneQueue, err := manualProducer.NewIphonePreparation(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, iphoneLibrary != "")
	if err != nil {
		return errors.New("fingerprint queue configuration failed")
	}
	defer iphoneQueue.Close()
	iphonePreparation := application.NewIphonePreparation(mediaStore, iphoneQueue, iphoneLibrary, os.Getenv("IMMICH_FORK_IPHONE_BACKUP_UPLOADS_ENABLED") != "false")
	timelineQueue, err := manualProducer.NewTimelineDates(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, !probe && os.Getenv("IMMICH_FORK_TIMELINE_DATE_FREEZE_ENABLED") != "false")
	if err != nil {
		return errors.New("timeline date queue configuration failed")
	}
	defer timelineQueue.Close()
	timelineDates := application.NewTimelineDates(ctx, mediaStore, timelineQueue)
	defer timelineDates.Close()
	pauses := jobqueue.NewQueuePauses(pool, manualProducer, cfg.PipelineAutoResume, cfg.PipelinePauseMs, cfg.PipelineCheckMs)
	pauseCtx, stopPauses := context.WithCancel(ctx)
	pauseDone := make(chan struct{})
	// 本 goroutine 只巡检暂停期限；退出时先取消并等待，再关闭借用的队列和数据库连接。
	go func() { defer close(pauseDone); pauses.Watch(pauseCtx) }()
	defer func() { stopPauses(); <-pauseDone }()
	metadata, err := jobqueue.NewMetadata(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return errors.New("metadata queue configuration failed")
	}
	defer metadata.Close()
	workflows := application.NewWorkflows(mediaStore, manualProducer)
	var identity *application.Identity
	assetRead := application.NewAssetRead(mediaStore, files, mediaStore)
	sidecar, err := jobqueue.NewSidecar(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return errors.New("sidecar queue configuration failed")
	}
	defer sidecar.Close()
	libraryJobs, err := jobqueue.NewLibraries(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return errors.New("library queue configuration failed")
	}
	defer libraryJobs.Close()
	download := application.NewDownload(mediaStore, mediaStore, files, cfg.MediaLocation, mediaStore)

	var configFile ports.ServerConfigFile
	if cfg.ConfigFile != "" {
		configFile = storage.ServerConfigFile{Path: cfg.ConfigFile}
	}
	info, err := application.NewServerInfo(store, files, configFile, application.ServerEnvironment{MachineLearningEnabled: cfg.MachineLearningEnabled, MachineLearningURL: cfg.MachineLearningURL, SetupAllowed: cfg.SetupAllowed, BuildMetadata: cfg.BuildMetadata, Versions: buildinfo.New(cfg.BuildData), LogLevel: cfg.LogLevel}, configBus)
	if err != nil {
		return errors.New("server information configuration failed")
	}
	// 读取现有配置并绑定更新；环境等级沿用原优先级，日志变更不修改公开 DTO。
	if effective, e := info.Configuration(ctx, "admin", false); e == nil {
		observability.ApplyConfiguration(effective, cfg.LogLevel)
	}
	panoramaCache, e := panorama.NewBackend(os.Getenv("IMMICH_FORK_INSTA360_CACHE_DIR"))
	if e != nil {
		return errors.New("panorama cache initialization failed")
	}
	agents, e := useragent.New()
	if e != nil {
		return e
	}
	panoramaService := application.NewPanorama(assetRead, mediaStore, panoramaCache, agents, os.Getenv("IMMICH_FORK_INSTA360_ENABLED") == "true")
	search := application.NewSearch(mediaStore, mediaStore)
	modelClient := machinelearning.NewTextEncoder(ctx, nil)
	defer modelClient.Close()
	revision, revisionSet := os.LookupEnv("IMMICH_FORK_TEXT_EMBEDDING_CACHE_REVISION")
	if !revisionSet {
		revision = "clip-text-v1"
	}
	textEmbeddings := application.NewTextEmbeddings(ctx, mediaStore, modelClient, revision, !probe && os.Getenv("IMMICH_FORK_TEXT_EMBEDDING_CACHE_PERSISTENCE") == "true")
	defer textEmbeddings.Close()
	unicode := searchunicode.New("/usr/local/bin/unimich-search-unicode")
	smartSearch := application.NewSmartSearch(search, mediaStore, postgres.NewHybridRanker(mediaStore, unicode), assetRead, info, textEmbeddings, unicode, modelClient, os.Getenv("IMMICH_FORK_MULTILINGUAL_SMART_SEARCH") == "true", os.Getenv("IMMICH_FORK_HYBRID_SEARCH") == "true")
	if !probe {
		if e := smartSearch.Refresh(ctx); e != nil {
			return errors.New("machine learning configuration failed")
		}
		stopSearch := configBus.SetSearchRefresh(ctx, smartSearch.Refresh)
		defer stopSearch()
	}
	// 认证回调只在监听后调用，此时 identity 已装配完成；先创建通知端口以解除构造依赖。
	realtime, err := socketio.New(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, func(authCtx context.Context, request *http.Request) (domain.Actor, error) {
		return httpapi.AuthenticateSocket(authCtx, request, identity)
	}, info.ReleaseOnConnect)
	if err != nil {
		return errors.New("socket transport setup failed")
	}
	defer realtime.Close()
	realtime.WatchMobileChanges(mediaStore.MobileChanges)
	media := application.NewMedia(mediaStore, files, metadata, workflows, realtime)
	var mediaUploads *contentstorage.Uploads
	if os.Getenv("IMMICH_FORK_CONTENT_STORAGE_ENABLED") == "true" {
		if os.Getenv("IMMICH_FORK_CONTENT_PHOTO_UPLOAD_ENABLED") != "" || os.Getenv("IMMICH_FORK_CONTENT_VIDEO_UPLOAD_ENABLED") != "" {
			mediaUploads = contentstorage.NewMediaUploads(contentCatalog, contentObjects, os.Getenv("IMMICH_FORK_CONTENT_PHOTO_UPLOAD_ENABLED") == "true", os.Getenv("IMMICH_FORK_CONTENT_VIDEO_UPLOAD_ENABLED") == "true")
		} else {
			mediaUploads = contentstorage.NewUploads(contentCatalog, contentObjects, os.Getenv("IMMICH_FORK_CONTENT_STORAGE_ACTIVATION") == "after-inventory")
		}
		media.UseContentGate(mediaUploads)
	}

	// 相簿刷新使用现有房间适配器；跨进程发布失败不应覆盖已提交写入或丢掉本地客户端通知。
	albums := application.NewAlbums(postgres.NewAlbumStore(pool), mediaStore, realtime, manualProducer)
	realtime.OnRestart(requestRestart)
	hlsFiles, err := storage.NewHLSFiles(cfg.MediaLocation, cfg.HLSTempDir)
	if err != nil {
		return errors.New("HLS media root unavailable")
	}
	defer hlsFiles.Close()
	hls, err := application.NewHLS(mediaStore, hlsFiles, realtime, assetRead, info)
	if err != nil {
		return errors.New("HLS configuration failed")
	}
	realtime.OnHLSSessionEnd(hls.SessionEnded)
	identity = application.NewIdentity(store, jobs, realtime, info)
	assetUpdate := application.NewAssetUpdate(mediaStore, sidecar, assetRead, cfg.MediaLocation, realtime, manualProducer)
	people := application.NewPeople(mediaStore, assetRead, files, files, manualProducer)
	assetOperations := application.NewAssetOperations(mediaStore, assetUpdate, manualProducer)
	licenseVerifier, err := licensecrypto.New(cfg.Environment)
	if err != nil {
		return err
	}
	// 原 FUTO schema/安装身份由 API 初始化，主应用迁移仍由原 worker 执行。
	futoDiscovery := futoconnections.NewWithExtraCA("", cfg.OAuthExtraCA)
	defer futoDiscovery.Close()
	futoConfig := application.NewFutoConfiguration(store, futoDiscovery)
	futoBootstrap := application.NewFutoBootstrap()
	var futoErr error
	var futoState *futostate.State
	if !probe {
		futoState = futostate.New(pool, filepath.Join(cfg.MediaLocation, "backups", "yucca"), filepath.Join(cfg.MediaLocation, "restic-cache"))
		defer futoState.Close()
		futoErr = futoState.Initialize(ctx)
		stopLockMonitor := futoState.Monitor(ctx, requestRestart)
		defer stopLockMonitor()
	}
	if futoErr == nil {
		futoErr = futoConfig.Bootstrap(ctx)
	}
	if futoErr != nil {
		// 原 bootstrap 会标记备份失败后继续提供主 API；错误只含阶段，不输出密钥。
		slog.Warn("Backup state bootstrap incomplete; main API remains available", "error", futoErr)
	}
	// 原 FUTO 网关使用独立 Redis key，认证回调仍复用原 HTTP all scope 并在网关限定管理员。
	futoRealtime, err := socketio.NewFuto(ctx, cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, func(check context.Context, request *http.Request) (domain.Actor, error) {
		return httpapi.AuthenticateSocket(check, request, identity)
	})
	if err != nil {
		return errors.New("backup socket transport setup failed")
	}
	defer futoRealtime.Close()
	futoProvider := futobackend.New(ctx, store, futoDiscovery, cfg.OAuthExtraCA)
	defer futoProvider.Close()
	futoConfig.SetBandwidthSink(futoProvider.SetBandwidth)
	resticTool := futorestic.New("/usr/local/bin/restic", filepath.Join(cfg.MediaLocation, "restic-cache"), store, futoDiscovery)
	futoBackends := application.NewFutoBackends(store, futoProvider, futoRealtime)
	futoRepositories := application.NewFutoRepositories(ctx, store, futoProvider, resticTool, futoRealtime)
	futoIntegrations := application.NewFutoIntegrations(store, mediaStore, info, cfg.MediaLocation, futoRepositories, futoBackends, resticTool, futoProvider)
	// 恢复健康探针可读取现存 FUTO schema，但不能刷新路径或启动写入回调。
	if !probe {
		configBus.SetBackupRefresh(ctx, func(refresh context.Context) error {
			if status, _ := futoBootstrap.Snapshot(); status != "ready" {
				return nil
			}
			return futoIntegrations.RefreshPaths(refresh)
		})
	}
	// 原计划在正常 API 启动时重建；恢复健康探针不启动时钟或写入时间/任务。
	// 原任务启动恢复和执行器只在正常 API 启动，健康探针不领取或改写账本。
	futoJobs := application.NewFutoJobs(ctx, store, futoRepositories, futoIntegrations, resticTool, &storage.FutoJobLogFiles{StatePath: filepath.Join(cfg.MediaLocation, "backups", "yucca")}, futoRealtime, futoProvider, func() bool { return futoState != nil && futoState.HasLock() }, filepath.Join(cfg.MediaLocation, "backups", "yucca"), backup.NewFutoDump(pool.Config().ConnConfig, files, cfg.MediaLocation), &storage.FutoRestoreStateFiles{StatePath: filepath.Join(cfg.MediaLocation, "backups", "yucca")})
	defer futoJobs.Close()
	futoRepositories.SetJobCancellation(futoJobs.CancelRepository)
	futoSupport := application.NewFutoSupport(ctx, store, futoProvider, &storage.FutoJobLogFiles{StatePath: filepath.Join(cfg.MediaLocation, "backups", "yucca")})
	futoJobs.SetSupport(futoSupport)
	futoSchedules := application.NewFutoSchedules(ctx, store, config.FutoScheduleTimezone(), func() bool { return futoState != nil && futoState.HasLock() }, futoJobs, futoProvider)
	defer futoSchedules.Close()
	futoIntegrations.SetConfigurationDependencies(futoSchedules, futoRealtime)
	if !probe && futoErr == nil {
		futoErr = futoSchedules.Start(ctx)
		if futoErr != nil {
			slog.Warn("Backup schedule bootstrap incomplete")
		}
	}
	if !probe && futoErr == nil {
		futoErr = futoJobs.Start(ctx)
		if futoErr != nil {
			slog.Warn("Backup job bootstrap incomplete")
		}
	}
	if !probe {
		futoBootstrap.Run(ctx, func(bootstrap context.Context) error {
			if futoErr != nil {
				return futoErr
			}
			if e := futoIntegrations.RefreshPaths(bootstrap); e != nil {
				return e
			}
			if !resticTool.Available(bootstrap) {
				slog.Warn("Backup tool unavailable; initialization completed")
			}
			return nil
		})
	}
	if !probe && futoErr == nil {
		// 原 FUTO 数据库钩子不接受进度回调；实际 SQL 恢复复用原生维护恢复器，密码不进入 argv/日志。
		pointRestore := backup.NewPostgresRestore(pool.Config().ConnConfig, files, cfg.MediaLocation)
		futoJobs.SetRestorePointHooks(func(restore context.Context, name string) error {
			operation, acquired, e := pointRestore.AcquireRestore(restore)
			if e != nil {
				return e
			}
			if !acquired {
				return errors.New("Database restore is already in progress")
			}
			defer operation.Close()
			// 原 SQL 终止旧业务连接；成功/失败返回后均丢弃池中的旧代连接，后续任务持久化使用新连接。
			return futoState.WithDatabaseRestore(restore, func() error {
				return operation.Restore(restore, name, func(string, float64) {})
			})
		}, func(bootstrap context.Context) error {
			// 原 bootstrap 记录失败但不向任务传播；恢复继续提示与模块 error 状态分别保留。
			futoBootstrap.Run(bootstrap, func(bootstrap context.Context) error {
				// 保留原核心 bootstrap 顺序：模块/身份、带宽、计划、当前任务之外的活动账本、集成路径。
				if e := futoState.Reinitialize(bootstrap); e != nil {
					return e
				}
				if e := futoConfig.Bootstrap(bootstrap); e != nil {
					return e
				}
				if e := futoSchedules.Reinitialize(bootstrap); e != nil {
					return e
				}
				if e := futoJobs.Reinitialize(bootstrap); e != nil {
					return e
				}
				if e := futoIntegrations.RefreshPaths(bootstrap); e != nil {
					return e
				}
				if !resticTool.Available(bootstrap) {
					slog.Warn("Backup tool unavailable; initialization completed")
				}
				return nil
			})
			return nil
		})
	}
	onboarding := application.NewFutoOnboarding(ctx, store, futoProvider, futoBootstrap, futoJobs, futoSupport)
	bindFutoDevelopment(onboarding, cfg.Environment, futoState, futoBootstrap, futoConfig, futoSchedules, futoJobs, futoIntegrations)
	photoEditFiles := &photoedit.Files{Root: os.Getenv("IMMICH_PHOTO_EDIT_DIR")}
	sharedLinks := application.NewSharedLinks(mediaStore)
	photoEditService := application.NewPhotoEdit(photoEditFiles.Root, os.Getenv("IMMICH_PHOTO_COPILOT_ENABLED") == "true", assetRead, mediaStore, mediaStore, photoEditFiles)
	photoModel := photocodex.NewAnalyzer(ctx, photocodex.AnalysisConfig{Home: os.Getenv("IMMICH_PHOTO_COPILOT_HOME"), Executable: os.Getenv("IMMICH_PHOTO_COPILOT_EXECUTABLE"), Model: os.Getenv("IMMICH_PHOTO_COPILOT_MODEL")})
	defer photoModel.Close()
	photoAnalysis := &application.PhotoEditAnalyzer{Service: photoEditService, Workspace: photoEditFiles, Original: &photoedit.Original{Assets: mediaStore, Reader: files, Home: os.Getenv("IMMICH_PHOTO_COPILOT_HOME")}, Model: &photoedit.Model{Analyzer: photoModel}}
	photoEditWriter := application.NewPhotoEditWriter(ctx, photoEditService, photoEditFiles, mediaStore, cfg.MediaLocation, photoAnalysis)
	defer photoEditWriter.Close()
	photoEditCommitter := application.NewPhotoEditCommitter(ctx, photoEditService, media, assetUpdate, mediaStore, files, jobs, realtime, mediaStore)
	defer photoEditCommitter.Close()
	var contentIndex *application.ContentIndexAdmin
	if contentSchema {
		indexQueue, cause := jobqueue.NewContentIndexQueue(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
		if cause != nil {
			return errors.New("Content index queue unavailable")
		}
		defer indexQueue.Close()
		contentIndex = application.NewContentIndexAdmin(contentCatalog, indexQueue, os.Getenv("IMMICH_FORK_CONTENT_STORAGE_ENABLED") == "true")
	}
	var contentProofs *application.ContentProofs
	// 图片、视频的免传与上传开关分别配置；旧未分类型部署保留原兼容门禁。
	if mediaUploads != nil {
		if os.Getenv("IMMICH_FORK_CONTENT_PHOTO_UPLOAD_ENABLED") != "" || os.Getenv("IMMICH_FORK_CONTENT_VIDEO_UPLOAD_ENABLED") != "" {
			contentProofs = application.NewContentProofs(ctx, media, contentstorage.NewMediaProofSources(mediaUploads, os.Getenv("IMMICH_FORK_CONTENT_PHOTO_PROOF_ENABLED") == "true", os.Getenv("IMMICH_FORK_CONTENT_VIDEO_PROOF_ENABLED") == "true"))
		} else {
			contentProofs = application.NewContentProofs(ctx, media, mediaUploads)
		}
		defer contentProofs.Close()
	}

	if err := mediaStore.ConfigureUnifiedSearch(ctx); err != nil {
		return err
	}
	mediaStore.StartSmartShares(ctx, func(raw []byte) (domain.StructuredSearch, error) { return httpapi.SmartShareFilter(raw) })
	searchCache := jobqueue.NewSearchCache(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	defer searchCache.Close()
	unifiedSearch := application.NewUnifiedSearch(ctx, smartSearch, mediaStore, searchCache)
	defer unifiedSearch.Close()
	geodata := application.NewGeodata(mediaStore, geodatafiles.NewCountryNames(cfg.BuildData))
	framing := application.NewFraming(mediaStore, storage.NewFramingIndex(os.Getenv("IMMICH_FORK_FRAMING_DIR")))
	framing.StartReports(ctx)
	apiHandler := httpapi.New(photoEditWriter, photoEditCommitter, photoEditService, panoramaService, smartSearch, iphonePreparation, timelineDates, application.NewSceneStacks(os.Getenv("IMMICH_FORK_SCENE_STACK_DIR") != "", &storage.SceneEvidenceFiles{Root: os.Getenv("IMMICH_FORK_SCENE_STACK_DIR")}, mediaStore), futoJobs, onboarding, application.NewFutoFilesystem(&storage.FutoFilesystemFiles{}), futoSchedules, futoRepositories, futoIntegrations, futoBackends, futoConfig, application.NewPasskeys(store, info), application.NewOAuth(store, store, oidcprovider.New(cfg.OAuthExtraCA), info, realtime, application.NewUserImages(store, files, jobs, info)), geodata, application.NewLicenses(store, store, licenseVerifier), application.NewAssetCopy(mediaStore, files, assetOperations), assetOperations, application.NewAssetFiles(mediaStore, assetRead, files, jobs), identity, albums, media, assetRead, download, application.NewAssetLifecycle(mediaStore, jobs, realtime), search, application.NewSync(postgres.NewSyncStore(pool)), assetUpdate, application.NewAssetMetadata(mediaStore, assetRead, assetUpdate), application.NewTags(mediaStore, mediaStore, sidecar, workflows), application.NewStacks(mediaStore, assetUpdate, realtime), sharedLinks, info, hls, application.NewActivities(mediaStore, albums), application.NewPartners(mediaStore), application.NewMemories(mediaStore), application.NewTimeline(mediaStore, albums, application.NewTags(mediaStore, mediaStore, sidecar, workflows)), application.NewNotifications(mediaStore), application.NewSearchPresets(mediaStore), application.NewAlbumCategories(mediaStore), application.NewDuplicates(mediaStore, sidecar, jobs, info, realtime), application.NewFolders(mediaStore), application.NewLibraries(mediaStore, files, libraryJobs, configBus), application.NewManualJobs(manualProducer, mediaStore, cfg.ExternalContentHashIndex, pauses), people, application.NewFaces(mediaStore, people, assetRead, assetUpdate), application.NewPeopleRelations(mediaStore, people, mediaStore, configBus, manualProducer), application.NewAssetEdits(mediaStore, assetRead, assetUpdate, manualProducer), workflows, application.NewOCR(mediaStore, assetRead), application.NewPlugins(mediaStore), application.NewDatabaseBackups(files), maintenance, application.NewUserImages(store, files, jobs, info), application.NewIntegrity(mediaStore, files, realtime), application.NewEmailPreviews(info, &email.Templates{}), application.NewTestEmails(store, info, &email.Templates{}, &email.SMTP{}), application.NewFutoAuth(store, futoProvider, info, futoRealtime, futoProvider, &futosession.Verifier{}), cfg.ExperimentalHLS, application.NewBackupSync(configBus), contentProofs, contentIndex, unifiedSearch, framing, application.NewGeoFill(mediaStore, geodata))
	// Engine.IO 独立处理协议路径，其余仍走原 chi 路由；不把握手当普通 API 鉴权失败。

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/futo-backups/socket.io" || strings.HasPrefix(r.URL.Path, "/api/futo-backups/socket.io/") {
			futoRealtime.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api/socket.io" || strings.HasPrefix(r.URL.Path, "/api/socket.io/") {
			realtime.ServeHTTP(w, r)
			return
		}
		apiHandler.ServeHTTP(w, r)
	})
	web, err := httpapi.NewWeb(webFiles, &application.Web{Links: sharedLinks, Info: info}, false, cfg.Environment, handler)
	if err != nil {
		return err
	}
	return serveAPI(ctx, cfg, web, restart)
}

// serveAPI 在 ctx 或 restart 结束时先停止接收并等待本代请求退出，防止两套路由同时监听。
// handler 属于本代，restart 只读且由 requestRestart 关闭；模式重建返回专用内部哨兵。
func serveAPI(ctx context.Context, cfg config.Config, handler http.Handler, restart <-chan struct{}) error {
	var err error
	server := &http.Server{Addr: cfg.Address, Handler: observability.HTTP(handler), ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan error, 1)
	// 本 goroutine 只拥有 ListenAndServe；关闭由当前函数在取消路径发起，结果通道不需关闭。
	go func() { done <- server.ListenAndServe() }()
	select {
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-restart:
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err = server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return errMaintenanceRestart
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err = server.Shutdown(shutdown)
		if err != nil {
			_ = server.Close()
		}
		return err
	}
}
