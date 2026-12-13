package app

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"

	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
)

// workerLibraryConfiguration 是原Library配置与库事件生命周期，不以空回调省略cron或文件监听。
// ctx控制当前操作；Initialize的ctx覆盖完整角色，Close由角色资源所有者负责。
type workerLibraryConfiguration interface {
	Initialize(context.Context, map[string]any) error
	Update(context.Context, map[string]any) error
}

// workerConfigurationRuntime 按原服务注册顺序编排完整配置钩子，不拥有被借用的模型/消费者/数据库。
// mutex串行化初始化与远端配置；事件快照仅用于对应钩子，不替代数据库中的配置缓存。
type workerConfigurationRuntime struct {
	mutex       sync.Mutex
	worker      *standardWorker
	core        *application.WorkerConfigurationLifecycle
	library     workerLibraryConfiguration
	clip        *application.WorkerCLIPConfiguration
	timeline    *workerTimelineRuntime
	initialized bool
}

// newWorkerConfigurationRuntime 借用已构造但未开放消费的worker/queues/library/clip，override为原环境日志等级。
// 所有依赖必需，返回对象不触发配置读取、锁、cron或模型请求。
func newWorkerConfigurationRuntime(worker *standardWorker, queues ports.WorkerQueueConcurrency, library workerLibraryConfiguration, clip *application.WorkerCLIPConfiguration, override string) (*workerConfigurationRuntime, error) {
	if worker == nil || queues == nil || library == nil || clip == nil {
		return nil, errors.New("complete worker configuration dependencies required")
	}
	core := application.NewWorkerConfigurationLifecycle(worker.background.configuration, observability.WorkerSettingsLogger{}, worker.processing.Models, queues, override)
	return &workerConfigurationRuntime{worker: worker, core: core, library: library, clip: clip}, nil
}

// Initialize 在完整角色ctx下强制加载配置，执行Globals优先级及原七个服务钩子；成功才允许开放消费者。
// 部分失败由角色退出清理，不重放已取得领导权或已经完成向量切换的前缀。
func (s *workerConfigurationRuntime) Initialize(ctx context.Context) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.initialized {
		return errors.New("worker configuration already initialized")
	}
	s.initialized = true
	snapshot, err := s.worker.background.configuration.WorkerConfiguration(ctx, false)
	if err != nil {
		return err
	}
	if err = s.core.ConfigureGlobals(ctx, snapshot); err != nil {
		return err
	}
	slog.Info("Initializing worker configuration", "stage", "backup")
	if err = s.worker.backupConfiguration.Initialize(ctx, snapshot); err != nil {
		return err
	}
	slog.Info("Initializing worker configuration", "stage", "integrity")
	if err = s.worker.integrityConfiguration.Initialize(ctx, snapshot); err != nil {
		return err
	}
	slog.Info("Initializing worker configuration", "stage", "library")
	if err = s.library.Initialize(ctx, snapshot); err != nil {
		return err
	}
	slog.Info("Initializing worker configuration", "stage", "queues-and-model")
	return s.configureRemaining(ctx, snapshot, nil, false)
}

// Update 按原远端server事件顺序应用old/new，最后应用Globals并失效缓存；失败保留已发生的前缀副作用。
// ctx由订阅生命周期控制；new/old均只读，不调用仅API注册的Version/Notification更新监听器。
func (s *workerConfigurationRuntime) Update(ctx context.Context, current, old map[string]any) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if !s.initialized {
		return errors.New("worker configuration not initialized")
	}
	if err := s.worker.backupConfiguration.Update(ctx, current); err != nil {
		return err
	}
	if err := s.worker.integrityConfiguration.Update(ctx, current); err != nil {
		return err
	}
	if err := s.library.Update(ctx, current); err != nil {
		return err
	}
	return s.configureRemaining(ctx, current, old, true)
}

// configureRemaining 在持有mutex时完成Metadata→Queue→CLIP→Template；更新再执行Globals→clearCache。
// current/old是原事件快照，old=nil仅表示首次初始化，不能用本地缓存伪造远端旧模型。
func (s *workerConfigurationRuntime) configureRemaining(ctx context.Context, current, old map[string]any, update bool) error {
	job, ok := current["job"].(map[string]any)
	if !ok {
		return errors.New("invalid worker job configuration")
	}
	metadata, ok := job["metadataExtraction"].(map[string]any)
	if !ok {
		return errors.New("invalid worker metadata configuration")
	}
	concurrency, ok := metadata["concurrency"].(float64)
	if !ok || math.IsNaN(concurrency) || math.IsInf(concurrency, 0) || concurrency < 1 || concurrency > float64(math.MaxInt32) || math.Trunc(concurrency) != concurrency {
		return errors.New("invalid worker metadata concurrency")
	}
	if err := s.worker.exifConcurrency.Configure(ctx, int(concurrency)); err != nil {
		return err
	}
	if s.timeline != nil && s.timeline.consumer != nil {
		if settings, exists := job["timelineDate"]; exists {
			entry, _ := settings.(map[string]any)
			limit, ok := entry["concurrency"].(float64)
			if !ok || limit < 1 || limit > domain.TimelineDateMaxConcurrency || math.Trunc(limit) != limit {
				return errors.New("invalid timeline concurrency")
			}
			if err := s.timeline.consumer.SetConcurrency(ctx, int(limit)); err != nil {
				return err
			}
		}
	}
	if err := s.core.ConfigureQueues(ctx, current); err != nil {
		return err
	}
	policy, err := application.WorkerSmartSearchConfiguration(current)
	if err != nil {
		return err
	}
	var previous *ports.WorkerSmartSearchPolicy
	if old != nil {
		value, err := application.WorkerSmartSearchConfiguration(old)
		if err != nil {
			return err
		}
		previous = &value
	}
	if err = s.clip.Configure(ctx, policy, previous); err != nil {
		return err
	}
	template, ok := current["storageTemplate"].(map[string]any)
	if !ok {
		return errors.New("invalid worker storage template configuration")
	}
	raw, ok := template["template"].(string)
	if !ok {
		return errors.New("invalid worker storage template")
	}
	if err = s.worker.media.template.ConfigureWorkerStorageTemplate(ctx, raw); err != nil {
		return err
	}
	if update {
		if err = s.core.ConfigureGlobals(ctx, current); err != nil {
			return err
		}
		return s.worker.background.configuration.ClearWorkerConfigurationCache(ctx)
	}
	return ctx.Err()
}
