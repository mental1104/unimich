package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIphoneReferencesOptions 是原显式启动开关；ExifTool使用独立backup读取进程，Role只允许原microservices消费。
type WorkerIphoneReferencesOptions struct {
	ExifTool, Role, SessionID string
	Enabled                   bool
}

// WorkerIphoneReferencesRuntime 拥有完整引用队列/巡检/源恢复及生产资源，Events供标准元数据和JobSuccess共用。
// 构造不消费；Start先完成初始化，Run监督退出。正常停止等待当前发布，故障调用Abort再等待Run/Close。
type WorkerIphoneReferencesRuntime struct {
	Events    *application.WorkerMetadataIphoneEvents
	Body      *application.WorkerIphoneReferences
	queue     *jobqueue.WorkerIphoneReferencesQueue
	metadata  *jobqueue.Metadata
	mutex     sync.Mutex
	abort     context.CancelFunc
	started   bool
	closeOnce sync.Once
	closeErr  error
}

// NewWorkerIphoneReferencesRuntime 借用cfg/pool，仅显式开启且配置历史根时创建自有连接；调用方最后Close。
// snapshot根的严格验证由Start保持原时序，cfg的库/路径验证错误不降级成停用。
func NewWorkerIphoneReferencesRuntime(cfg config.Config, pool *pgxpool.Pool, options WorkerIphoneReferencesOptions) (result *WorkerIphoneReferencesRuntime, err error) {
	if pool == nil {
		return nil, errors.New("reference runtime database pool required")
	}
	store := postgres.NewWorkerIphoneReferencesStore(pool)
	runtime := &WorkerIphoneReferencesRuntime{}
	runtime.Events, err = application.NewWorkerMetadataIphoneEvents(store, nil, false, "", "", "")
	if err != nil {
		return nil, err
	}
	if !options.Enabled {
		return runtime, nil
	}
	library, err := cfg.IphoneBackup.Library()
	if err != nil {
		return nil, err
	}
	if library == nil || cfg.IphoneBackup.HistoricalRoot == "" {
		return runtime, nil
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, runtime.Close())
		}
	}()
	root, historical := filepath.Clean(cfg.IphoneBackup.Root), filepath.Clean(cfg.IphoneBackup.HistoricalRoot)
	runtime.queue, err = jobqueue.NewWorkerIphoneReferencesQueue(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB, true, *library, store)
	if err != nil {
		return nil, err
	}
	runtime.Events, err = application.NewWorkerMetadataIphoneEvents(store, runtime.queue, true, *library, root, historical)
	if err != nil {
		return nil, err
	}
	exif, err := metadata.NewWorkerMetadataExif(options.ExifTool)
	if err != nil {
		return nil, err
	}
	files := storage.WorkerIphoneReferenceImageFiles{}
	reader, err := metadata.NewWorkerIphoneReferenceReader(exif, files)
	if err != nil {
		return nil, err
	}
	// 配置投影保持原每次读取的库校验；不把调用者传入的资产路径当可信scope。
	currentConfig := func() (*ports.WorkerIphoneReferenceConfig, error) {
		id, e := cfg.IphoneBackup.Library()
		if e != nil || id == nil {
			return nil, e
		}
		return &ports.WorkerIphoneReferenceConfig{LibraryID: *id, Root: root, HistoricalRoot: historical, SnapshotRoot: cfg.IphoneBackup.SnapshotRoot}, nil
	}
	references, err := application.NewWorkerIphoneReferenceService(postgres.NewWorkerIphoneReferenceServiceStore(pool), storage.WorkerIphoneReferenceServiceFiles{}, reader, currentConfig)
	if err != nil {
		return nil, err
	}
	sources := application.NewWorkerIphoneSourceRefresh(postgres.NewWorkerIphoneSourceRefreshStore(pool), storage.WorkerIphoneSourceRefreshFiles{}, reader, currentConfig)
	runtime.metadata, err = jobqueue.NewMetadata(cfg.RedisAddress, cfg.RedisUsername, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return nil, err
	}
	runtime.Body, err = application.NewWorkerIphoneReferences(store, runtime.queue, files, reader, references, sources, runtime.metadata, runtime.Events, currentConfig, true, options.Role == "microservices", options.SessionID)
	if err != nil {
		return nil, err
	}
	return runtime, nil
}

// Start 在角色故障取消域内启动原消费者与首次巡检；普通ctx取消由Run先排空，不中断已进入发布事务。
func (s *WorkerIphoneReferencesRuntime) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mutex.Lock()
	if s.started {
		s.mutex.Unlock()
		return errors.New("reference runtime already started")
	}
	s.started = true
	if s.Body == nil {
		s.mutex.Unlock()
		return nil
	}
	scope, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.abort = cancel
	s.mutex.Unlock()
	return s.Body.Start(scope)
}

// Run 监督已经Start的消费者；ctx取消正常排空，消费者异常提前退出返回错误让外层终止整个角色。
// 返回时已等待巡检、实际消费者与自有生产端退出，不释放借用pool。
func (s *WorkerIphoneReferencesRuntime) Run(ctx context.Context) error {
	s.mutex.Lock()
	started := s.started
	s.mutex.Unlock()
	if !started {
		return errors.New("reference runtime must be started before run")
	}
	var done <-chan struct{}
	if s.queue != nil {
		done = s.queue.Done()
	}
	select {
	case <-ctx.Done():
		return s.Close()
	case <-done:
		if ctx.Err() != nil {
			return s.Close()
		}
		// 消费者异常退出时终止同一故障域的巡检，不能继续生产后把不完整角色留为ready。
		s.Abort()
		return errors.Join(errors.New("reference worker stopped unexpectedly"), s.queue.RunError(), s.Close())
	}
}

// Abort 仅在维护/租约故障时取消实际作业及巡检；调用者仍需等待Run或Close，不能提前释放数据库。
func (s *WorkerIphoneReferencesRuntime) Abort() {
	s.mutex.Lock()
	cancel := s.abort
	s.mutex.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Close 幂等停止新事件并等当前发布、巡检和消费者，再关闭元数据生产端；不删除队列或任何原片。
func (s *WorkerIphoneReferencesRuntime) Close() error {
	s.closeOnce.Do(func() {
		if s.Events != nil {
			s.Events.Close()
		}
		if s.Body != nil {
			s.closeErr = s.Body.Close()
		} else if s.queue != nil {
			s.closeErr = s.queue.Close()
		}
		if s.metadata != nil {
			s.closeErr = errors.Join(s.closeErr, s.metadata.Close())
		}
		s.Abort()
	})
	return s.closeErr
}
