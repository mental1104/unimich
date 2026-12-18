package app

import (
	"context"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/schedule"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// workerRoleOptions 是数据库/挂载启动完成后的完整角色输入，不允许用占位实现替代实际依赖。
type workerRoleOptions struct {
	Standard                                 workerStandardOptions
	TimelineEnabled                          bool
	TimelineBackupRoot                       string
	References                               WorkerIphoneReferencesOptions
	FingerprintConcurrency                   *string
	PluginCore, PluginExternal               string
	PluginDevelopment, PluginExternalAllowed bool
}

// workerRole 拥有标准及三个自定义队列、配置订阅、watch/cron与负载门；数据库租约由外层持有。
// 构造不开放标准消费；调用Start完成配置，再Run监督，退出并排空后才可Close或释放外层pool。
type workerRole struct {
	capture       func(context.Context) error
	semantic      func(context.Context) error
	backfill      func(context.Context) error
	standard      *standardWorker
	consumers     *standardConsumers
	timeline      *workerTimelineRuntime
	references    *WorkerIphoneReferencesRuntime
	fingerprints  *WorkerIphoneFingerprintsRuntime
	library       *application.WorkerLibraryLifecycle
	configuration *workerConfigurationRuntime
	loads         *jobqueue.WorkerLoadQueues
	subscription  *events.WorkerServerSubscription
	hls           *application.WorkerHLS
	bus           *events.ConfigBus
	cfg           config.Config
	options       workerRoleOptions
	mutex         sync.Mutex
	started       bool
	releases      []func() error
	closeOnce     sync.Once
	closeErr      error
}

// newWorkerRole 借用已经完成schema/存储启动的pool、Redis、配置bus、指标和ICU；不拥有这些外层资源。
// vectors必须来自同一数据库bootstrap结果且被标准处理器共同借用，部分构造失败逆序清理自有资源。
func newWorkerRole(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, client *redis.Client, bus *events.ConfigBus, metrics ports.WorkerJobEvents, text ports.RawPairingText, vectors *postgres.WorkerVectorState, options workerRoleOptions) (result *workerRole, err error) {
	if pool == nil || client == nil || bus == nil || metrics == nil || text == nil || vectors == nil {
		return nil, errors.New("complete worker role shared resources required")
	}
	w := &workerRole{bus: bus, cfg: cfg, options: options}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	w.timeline, err = newWorkerTimelineRuntime(ctx, cfg, pool, client, options.TimelineEnabled, options.Standard.Metadata.ExifTool, options.TimelineBackupRoot)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.timeline.Close)
	w.references, err = NewWorkerIphoneReferencesRuntime(cfg, pool, options.References)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.references.Close)
	w.standard, err = newStandardWorker(ctx, cfg, pool, bus, metrics, text, w.timeline.Dates, w.references.Events, options.Standard)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.standard.Close)
	w.capture = func(ctx context.Context) error {
		return runCapture(ctx, postgres.NewIdentityStore(pool), w.standard.metadata.captureFiles, w.standard.media.captureRenderer, options.Standard.Metadata.ExifTool)
	}
	w.semantic = func(ctx context.Context) error { return runSemantic(ctx, pool, w.standard.background.configuration) }
	w.backfill = func(ctx context.Context) error {
		return runPipelineBackfill(ctx, pool, client, w.standard.background.configuration)
	}
	process := w.standard.execution.Run
	if w.timeline.body != nil {
		w.timeline.body.Intake = w.standard.metadata.single
		process = jobqueue.AfterIntakeDate(w.timeline.queue, postgres.NewWorkerTimelineStore(pool).NeedsIntakeDate, process)
	}
	w.consumers, err = newStandardConsumers(ctx, cfg, process)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.consumers.Close)
	m := w.standard.management
	settings := options.Standard.Library
	w.library, err = application.NewWorkerLibraryLifecycle(m.library, postgres.NewWorkerLibraryLifecycleStore(pool), storage.WorkerLibraryWatchFiles{Matcher: m.libraryMatcher}, schedule.NewWorkerLibraryLifecycleCron(nil), m.libraryJobs, ports.WorkerLibraryLifecycleOptions{ManualScanOnly: settings.ManualScanOnly, DirectoryRoot: settings.DirectoryRoot, DirectoryRootsSetting: settings.DirectoryRootsSetting, DirectoryStateRoot: settings.DirectoryStateRoot})
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.library.Close)
	clip, err := application.NewWorkerCLIPConfiguration(vectors)
	if err != nil {
		return nil, err
	}
	w.configuration, err = newWorkerConfigurationRuntime(w.standard, w.consumers.concurrency, w.library, clip, cfg.LogLevel)
	if err != nil {
		return nil, err
	}
	w.loads, err = jobqueue.NewWorkerLoadQueues(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.loads.Close)
	return w, nil
}

// Start 在完整角色ctx下完成原启动职责、配置与插件加载，最后订阅远端事件并开放标准消费。
// 失败由调用方关闭整个角色，不能在部分初始化状态继续报告ready或自动重复已提交的副作用。
func (w *workerRole) Start(ctx context.Context, pool *pgxpool.Pool) error {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if w.started {
		return errors.New("complete worker role already started")
	}
	w.started = true
	var err error
	w.fingerprints, err = NewWorkerIphoneFingerprintsRuntime(ctx, w.cfg, pool, "microservices", w.options.FingerprintConcurrency)
	if err != nil {
		return err
	}
	w.releases = append(w.releases, w.fingerprints.Close)
	if err = w.references.Start(ctx); err != nil {
		return err
	}
	if err = w.standard.background.StartVersion(ctx); err != nil {
		return err
	}
	w.configuration.timeline = w.timeline
	if err = w.configuration.Initialize(ctx); err != nil {
		return err
	}
	if err = w.standard.workflow.StartPlugins(ctx, w.options.PluginCore, w.options.PluginExternal, w.options.PluginDevelopment, w.options.PluginExternalAllowed); err != nil {
		return err
	}
	hlsStore := postgres.NewWorkerHLSStore(pool)
	hlsFiles := storage.NewWorkerHLSDirectories(w.cfg.MediaLocation, w.cfg.HLSTempDir)
	w.hls, err = application.NewWorkerHLS(ctx, hlsStore, hlsFiles, w.bus, w.options.Standard.Media.FFmpeg, workerEnvironment("IMMICH_FORK_PLAYBACK_ACCEL", "") == "qsv")
	if err != nil {
		return err
	}
	w.releases = append(w.releases, w.hls.Close)
	if w.cfg.HLSTempDir != "" {
		w.hls.StartCacheMaintenance(hlsStore, hlsFiles)
	}
	w.subscription, err = w.bus.SubscribeWorkerServer(ctx, w.applyServerEvent)
	if err != nil {
		return err
	}
	if err = w.loads.PauseDisabled(ctx); err != nil {
		return err
	}
	return w.consumers.ResumeWork(ctx)
}

// applyServerEvent 按原服务事件处理远端配置及三类库变化；不额外执行API端本地事件监听器。
func (w *workerRole) applyServerEvent(ctx context.Context, event events.WorkerServerEvent) error {
	switch event.Name {
	case "HlsSessionRequest", "HlsSessionEnd", "HlsHeartbeat", "HlsSegmentRequest":
		return w.hls.Handle(event.Name, event.HLS)
	case "ConfigUpdate":
		return w.configuration.Update(ctx, event.NewConfig, event.OldConfig)
	case "LibraryCreate", "LibraryUpdate", "LibraryDelete":
		return w.library.Refresh(ctx)
	default:
		return errors.New("unsupported worker server event")
	}
}

// Abort 在维护门/数据库租约失效或消费者故障时取消实际工作；必须继续等Run返回再释放外部资源。
func (w *workerRole) Abort() {
	w.consumers.Abort()
	w.timeline.Abort()
	w.references.Abort()
	if w.fingerprints != nil {
		w.fingerprints.Abort()
	}
}

// Run 监督标准队列、三个自定义队列和视频负载门；任一意外退出都使全角色停止，返回前收齐全部退出结果。
// ctx正常取消只排空在途；Abort由外层租约监督器单独调用，不能将普通停止变成取消原子写入。
func (w *workerRole) Run(ctx context.Context) error {
	w.mutex.Lock()
	started := w.started && w.fingerprints != nil
	w.mutex.Unlock()
	if !started {
		return errors.New("complete worker role not started")
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	type outcome struct {
		name string
		err  error
	}
	tasks := []struct {
		name string
		run  func(context.Context) error
	}{
		{"semantic-enrichment", w.semantic}, {"capture-analysis", w.capture}, {"pipeline-backfill", w.backfill}, {"standard", w.consumers.Run}, {"timeline", w.timeline.Run}, {"references", w.references.Run}, {"fingerprints", w.fingerprints.Run},
		{"video-load", func(ctx context.Context) error { return w.consumers.RunVideoGate(ctx, w.loads) }},
	}
	done := make(chan outcome, len(tasks))
	for _, task := range tasks {
		go func() { done <- outcome{task.name, task.run(child)} }()
	}
	var result error
	for range tasks {
		item := <-done
		if ctx.Err() == nil && child.Err() == nil {
			if item.err == nil {
				item.err = errors.New("worker component stopped unexpectedly: " + item.name)
			}
			result = errors.Join(result, item.err)
			w.Abort()
			cancel()
		} else if item.err != nil && !errors.Is(item.err, context.Canceled) {
			result = errors.Join(result, item.err)
		}
	}
	return result
}

// Close 在Run和配置事件已退出后逆序释放全部自有资源；未启动构造失败也可调用，不关闭外部租约/pool。
func (w *workerRole) Close() error {
	w.closeOnce.Do(func() {
		if w.subscription != nil {
			w.closeErr = errors.Join(w.closeErr, w.subscription.Close())
		}
		for i := len(w.releases) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.releases[i]())
		}
	})
	return w.closeErr
}
