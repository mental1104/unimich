package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/adapters/workerthumbnails"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerMediaTools 指向镜像内实际原生工具/临时目录，ProcessInvalid沿原图像配置；不承接任意任务命令。
type workerMediaTools struct {
	Image, ExifTool, FFmpeg, Temporary string
	ProcessInvalid                     bool
}

// mediaWorker 为缩略图、编辑、视频、派生迁移和模板共享图像/视频原语及媒体根。
// 默认禁用的三个队列仍绑定完整主体供静态清单核对，不能由构造器自动启用。
type mediaWorker struct {
	captureRenderer *workerthumbnails.Renderer
	queue           *application.WorkerThumbnailsQueueAll
	asset           *application.WorkerAssetThumbnails
	person          *application.WorkerPersonThumbnail
	video           *application.WorkerVideo
	migration       *application.WorkerFileMigration
	template        *application.WorkerStorageTemplate
	interfaces      ports.WorkerVideoInterfaces
	releases        []func() error
	closeOnce       sync.Once
	closeErr        error
}

// newMediaWorker 借用共享pool/policy/清理生产端，构造真实固定工具适配并探测一次原硬件接口。
// ctx取消传播；不扫描图库、不渲染文件、不移动媒体、不初始化模板配置或启动消费者。
// 返回对象拥有本次媒体句柄/生产端；消费者排空后Close，部分构造失败逆序回收。
func newMediaWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, policy *application.ServerInfo, cleanup ports.AssetFileJobs, tools workerMediaTools, clock func() time.Time) (result *mediaWorker, err error) {
	if pool == nil || policy == nil || cleanup == nil || clock == nil {
		return nil, errors.New("media worker shared dependencies required")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	w := &mediaWorker{}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.Close())
		}
	}()
	store := postgres.NewIdentityStore(pool)
	paths, err := storage.NewWorkerMediaPaths(cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	files, err := storage.NewMediaFiles(cfg.MediaLocation, postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup))
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, files.Close)
	contentReader, err := useWorkerContentReader(ctx, pool, files, cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	if contentReader != nil {
		w.releases = append(w.releases, contentReader.Close)
	}
	renderer, err := workerthumbnails.NewRenderer(tools.Image, tools.ExifTool, tools.Temporary)
	if err != nil {
		return nil, err
	}
	video, err := workerthumbnails.NewVideoRenderer(tools.FFmpeg)
	if err != nil {
		return nil, err
	}
	thumbJobs, err := jobqueue.NewWorkerThumbnailsProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, thumbJobs.Close)
	w.queue = application.NewWorkerThumbnailsQueueAll(store, policy, thumbJobs, clock)
	w.asset = application.NewWorkerAssetThumbnails(store, policy, policy, renderer, video, paths, storage.WorkerFileMigrationFiles{}, files, cleanup, tools.ProcessInvalid)
	w.captureRenderer = renderer
	w.asset.OnHistogram = enqueueHistogram(store)
	w.person = application.NewWorkerPersonThumbnail(store, policy, renderer, paths, storage.WorkerFileMigrationFiles{}, tools.ProcessInvalid)
	w.interfaces, err = (storage.WorkerVideoDevices{}).ProbeWorkerVideoInterfaces(ctx)
	if err != nil {
		return nil, err
	}
	// 显式沿原DISABLED_JOB_QUEUES构造停用生产端，不能因Go主体已实现而改变原产品开关。
	videoJobs, err := jobqueue.NewWorkerVideoProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, false)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, videoJobs.Close)
	w.video = application.NewWorkerVideo(store, policy, video, paths, storage.WorkerFileMigrationFiles{}, videoJobs, cleanup, w.interfaces, cfg.ExperimentalHLS, clock)
	migrationJobs, err := jobqueue.NewWorkerFileMigrationProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, false)
	if err != nil {
		return nil, err
	}
	w.releases = append(w.releases, migrationJobs.Close)
	w.migration = application.NewWorkerFileMigration(store, policy, migrationJobs, storage.WorkerFileMigrationFiles{}, paths)
	templateStore, err := postgres.NewWorkerStorageTemplateStore(pool)
	if err != nil {
		return nil, err
	}
	templates, err := storage.NewWorkerStorageTemplateRenderer()
	if err != nil {
		return nil, err
	}
	w.template = application.NewWorkerStorageTemplate(templateStore, policy, storage.WorkerStorageTemplateFiles{}, paths, templates)
	return w, nil
}

// Close 在完整角色停止全部相关业务后释放本次生产端和媒体根句柄，不关闭借用清理队列/pool/policy。
// 关闭幂等、逆序且不会因首个错误跳过其余资源，不删除任何原片、派生文件或作业。
func (w *mediaWorker) Close() error {
	w.closeOnce.Do(func() {
		for i := len(w.releases) - 1; i >= 0; i-- {
			w.closeErr = errors.Join(w.closeErr, w.releases[i]())
		}
	})
	return w.closeErr
}
