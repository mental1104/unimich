package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/geodata"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// metadataWorkerOptions 指向镜像内冻结工具/时区数据；两个队列开关沿原策略，由角色统一配置。
type metadataWorkerOptions struct {
	ExifTool, FFprobe, GeoTZIndex, GeoTZData string
	TemplateEnabled, EncodeEnabled           bool
	ExifConcurrency                          ports.WorkerExifConcurrency
}

// metadataWorker 组合两个元数据业务主体与六路真实事件；只拥有 closers 内的文件句柄和生产者。
// timeline/references 属于完整角色，必须在本对象停止并排空后关闭；构造本身不扫描或启动消费者。
type metadataWorker struct {
	captureFiles *storage.MediaFiles
	single       *application.WorkerMetadata
	all          *application.WorkerMetadataQueue
	events       *application.WorkerMetadataEvents
	closers      []io.Closer
	closeOnce    sync.Once
	closeErr     error
}

// newMetadataWorker 按 cfg 共享媒体根/Redis/数据库，借用 policy、bus、timeline、references、uuid 和 clock。
// ctx 取消即停止构造；pool 连接预算由完整角色管理。工具/数据缺失直接失败，不用空回调跳过重分支。
// 返回对象须在全部调用退出后 Close；部分构造失败只回收自己创建的资源，不关闭借用依赖。
func newMetadataWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, policy ports.WorkerMetadataConfig, bus *events.ConfigBus, timeline *application.TimelineDates, references *application.WorkerMetadataIphoneEvents, options metadataWorkerOptions, uuid func() (string, error), clock func() time.Time) (result *metadataWorker, err error) {
	if pool == nil || policy == nil || bus == nil || timeline == nil || references == nil || uuid == nil || clock == nil {
		return nil, errors.New("metadata worker dependencies required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath(options.FFprobe); err != nil {
		return nil, errors.New("metadata ffprobe executable is unavailable")
	}
	w := &metadataWorker{}
	defer func() {
		if err != nil {
			err = errors.Join(err, w.closeResources())
		}
	}()
	store := postgres.NewIdentityStore(pool)
	media := postgres.NewWorkerMediaStore(pool, cfg.IphoneBackup)
	files, err := storage.NewMediaFiles(cfg.MediaLocation, media)
	if err != nil {
		return nil, err
	}
	w.captureFiles = files
	w.closers = append(w.closers, files)
	contentReader, err := useWorkerContentReader(ctx, pool, files, cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	if contentReader != nil {
		w.closers = append(w.closers, contentReader)
	}
	paths, err := storage.NewWorkerMediaPaths(cfg.MediaLocation)
	if err != nil {
		return nil, err
	}
	exif, err := metadata.NewWorkerMetadataExif(options.ExifTool, options.ExifConcurrency)
	if err != nil {
		return nil, err
	}
	geo, err := metadata.NewWorkerMetadataGeoTZ(options.GeoTZIndex, options.GeoTZData)
	if err != nil {
		return nil, err
	}
	if data, err := os.Stat(options.GeoTZData); err != nil || !data.Mode().IsRegular() {
		return nil, errors.New("metadata timezone data is unavailable")
	}
	jobs, err := jobqueue.NewMetadata(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.closers = append(w.closers, jobs)
	thumbnails, err := jobqueue.NewWorkerThumbnailsProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.closers = append(w.closers, thumbnails)
	motionJobs, err := jobqueue.NewWorkerMetadataMotionProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, options.EncodeEnabled)
	if err != nil {
		return nil, err
	}
	w.closers = append(w.closers, motionJobs)
	eventJobs, err := jobqueue.NewWorkerMetadataEventProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.closers = append(w.closers, eventJobs)
	workflowJobs, err := jobqueue.NewWorkerOCRProducer(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	w.closers = append(w.closers, workflowJobs)
	workflow := application.NewWorkerOCRWorkflowEvents(store, workflowJobs)
	w.events, err = application.NewWorkerMetadataEvents(store, eventJobs, timeline, references, application.NewWorkerMetadataNotifications(store, bus), workflow, options.TemplateEnabled)
	if err != nil {
		return nil, err
	}
	// 新增 motion 沿原实现递归进入同一个提取主体；业务层自行重投尚未分类的 VIDEO。
	extract := func(ctx context.Context, id string) error {
		payload, err := json.Marshal(struct {
			ID string `json:"id"`
		}{id})
		if err != nil {
			return err
		}
		_, err = w.single.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "metadataExtraction", Name: "AssetExtractMetadata", Data: payload})
		return err
	}
	backupLocation, _ := config.BackupTimeLocation(cfg.IphoneBackup.Zone)
	w.single = application.NewWorkerMetadata(application.WorkerMetadataDependencies{
		BackupLocation: backupLocation, BackupRoot: cfg.IphoneBackup.Root,
		Store: store, Config: policy, Reader: metadata.NewWorkerMetadataReader(exif, metadata.NewWorkerMetadataProbe(options.FFprobe), geo), Files: files, Tags: media,
		Geocoder: application.NewGeodata(media, geodata.NewCountryNames(cfg.BuildData)), Jobs: jobs,
		Faces:  application.NewWorkerMetadataFaces(store, thumbnails, uuid),
		Motion: application.NewWorkerMetadataMotion(store, storage.WorkerMetadataMotionFiles{}, exif, paths, motionJobs, extract, uuid, clock),
		Live:   application.NewWorkerMetadataLive(store, bus), Events: w.events, Clock: clock,
	})
	w.all = application.NewWorkerMetadataQueue(store, jobs, clock)
	return w, nil
}

// HandleWorkerJob 仅路由原两种任务；视频队列共享提取主体，保留外层执行器所见的原 queue 与 payload。
// 未知队列/任务返回错误，禁止将未装配路径确认成功。ctx 取消交由实际工具和仓库传播。
func (w *metadataWorker) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue == "metadataExtraction" && job.Name == "AssetExtractMetadataQueueAll" {
		return w.all.HandleWorkerJob(ctx, job)
	}
	if (job.Queue == "metadataExtraction" || job.Queue == "videoMetadataExtraction") && job.Name == "AssetExtractMetadata" {
		job.Queue = "metadataExtraction"
		return w.single.HandleWorkerJob(ctx, job)
	}
	return "", errors.New("unsupported metadata worker job")
}

// closeResources 逆序释放本次构造资源，遇错仍继续；只由构造失败或 Close 调用，不触碰借用资源。
func (w *metadataWorker) closeResources() error {
	var result error
	for i := len(w.closers) - 1; i >= 0; i-- {
		result = errors.Join(result, w.closers[i].Close())
	}
	return result
}

// Close 在消费者已停止后等待异步日期发现收束，再释放自有资源；调用幂等，不暂停/清空队列。
func (w *metadataWorker) Close() error {
	w.closeOnce.Do(func() { w.events.WaitForDiscovery(); w.closeErr = w.closeResources() })
	return w.closeErr
}
