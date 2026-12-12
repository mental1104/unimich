package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerStandardOptions 是角色装配输入；工具、索引状态和Library范围均由启动配置显式提供。
type workerStandardOptions struct {
	Metadata metadataWorkerOptions
	Media    workerMediaTools
	Indices  workerVectorDependencies
	Library  ports.WorkerLibraryOptions
}

// standardWorker 组合全部68个标准主体与完整任务执行器，配置/模型/媒体资源在角色内共享。
// 此对象不创建队列消费者或替代启动钩子；外层在完成配置、锁和bootstrap后才可使用execution。
type standardWorker struct {
	background             *backgroundWorker
	sidecar                *sidecarWorker
	processing             *processingWorker
	media                  *mediaWorker
	management             *managementWorker
	backupConfiguration    *backupConfiguration
	integrityConfiguration *integrityConfiguration
	exifConcurrency        *metadata.WorkerExifConcurrency
	metadata               *metadataWorker
	workflow               *workflowWorker
	router                 *application.WorkerBodyRouter
	execution              *application.WorkerExecution
	releases               []func() error
	closeOnce              sync.Once
	closeErr               error
}

// newStandardWorker 借用角色pool/bus/metrics/ICU及自定义日期/引用事件，完整构造所有标准业务后才返回。
// ctx取消传播；构造可能建立Redis订阅，但不取任务、不执行媒体业务、不迁移数据库或自动启动cron。
// 任一必需主体构造失败逆序清理自有资源，不能降级成部分队列；成功后由外层先排空消费者再Close。
func newStandardWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, bus *events.ConfigBus, metrics ports.WorkerJobEvents, text ports.RawPairingText, timeline *application.TimelineDates, references *application.WorkerMetadataIphoneEvents, options workerStandardOptions) (result *standardWorker, err error) {
	if pool == nil || bus == nil || metrics == nil || text == nil || timeline == nil || references == nil {
		return nil, errors.New("complete standard worker shared dependencies required")
	}
	w := &standardWorker{}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	clock := time.Now
	w.background, err = newBackgroundWorker(cfg, pool, bus, metrics, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.background.Close)
	policy := w.background.configuration
	w.exifConcurrency, err = metadata.NewWorkerExifConcurrency(1)
	if err != nil {
		return nil, err
	}
	options.Metadata.ExifConcurrency = w.exifConcurrency
	w.sidecar, err = newSidecarWorker(cfg, pool, metrics, options.Media.ExifTool, clock, w.exifConcurrency)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.sidecar.Close)
	w.processing, err = newProcessingWorker(ctx, cfg, pool, policy, w.background.people, metrics, options.Indices, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.processing.Close)
	w.media, err = newMediaWorker(ctx, cfg, pool, policy, w.background.jobs, options.Media, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.media.Close)
	w.management, err = newManagementWorker(ctx, cfg, pool, policy, bus, options.Library, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.management.Close)
	// 定时资源归角色所有，构造不抢领导锁；配置初始化时才启动，逆序关闭先等入队再关管理资源。
	w.backupConfiguration, err = newBackupConfiguration(cfg, w.management.backupStore)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.backupConfiguration.Close)
	w.integrityConfiguration, err = newIntegrityConfiguration(cfg, pool)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.integrityConfiguration.Close)
	// 与原默认停用清单一致；完整实现和构造成功均不意味着这些业务队列被产品重新启用。
	options.Metadata.TemplateEnabled = false
	options.Metadata.EncodeEnabled = false
	w.metadata, err = newMetadataWorker(ctx, cfg, pool, policy, bus, timeline, references, options.Metadata, workerDuplicateUUID, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.metadata.Close)
	w.workflow, err = newWorkflowWorker(ctx, cfg, pool, w.background.jobs, clock)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, w.workflow.Close)
	store := postgres.NewIdentityStore(pool)
	raw := application.NewRawPairing(postgres.NewRawPairingStore(pool, text), bus)
	w.router, err = application.NewWorkerBodyRouter(application.WorkerBodies{
		Background: w.background.handlers, Sidecar: w.sidecar.handlers, Metadata: w.metadata, Raw: raw,
		Video: w.media.video, FaceDetection: w.processing.detection, FacialRecognition: w.processing.recognition, SmartSearch: w.processing.smart, Duplicates: w.processing.duplicates.body,
		ThumbnailsQueue: w.media.queue, AssetThumbnails: w.media.asset, PersonThumbnails: w.media.person, Template: w.media.template, Migration: w.media.migration,
		Library: w.management.library, Notifications: w.management.notifications, Backup: w.management.backup, OCR: w.processing.ocr.body, Workflow: w.workflow.body, Integrity: w.management.integrity,
	})
	if err != nil {
		return nil, err
	}
	failureEvents, err := application.NewWorkerJobErrorNotifications(postgres.NewWorkerJobAdmins(pool), postgres.NewWorkerNotificationStore(pool), bus)
	if err != nil {
		return nil, err
	}
	lifecycle, err := application.NewWorkerJobLifecycle(metrics, references, failureEvents)
	if err != nil {
		return nil, err
	}
	jobs, err := jobqueue.NewWorkerFollowUpProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, jobs.Close)
	follow, err := application.NewWorkerFollowUp(store, jobs, bus, w.sidecar.follow, false, cfg.ExperimentalHLS)
	if err != nil {
		return nil, err
	}
	follow.EnablePhotoPairReview(w.metadata.events)
	w.execution = application.NewWorkerExecution(w.router, lifecycle, store, follow)
	return w, nil
}

// Close 在完整角色停止并等待标准/自定义任务与配置回调后逆序回收自有资源。
// 借用的timeline/references/bus/pool留给外层关闭，不以取消信号替代任务已退出。
func (w *standardWorker) Close() error {
	w.closeOnce.Do(func() {
		for i := len(w.releases) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.releases[i]())
		}
	})
	return w.closeErr
}
