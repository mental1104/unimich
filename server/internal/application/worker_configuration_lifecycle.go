package application

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerConfigurationLifecycle 迁移 SystemConfig/Queue 的 worker 核心配置钩子；其他模块钩子仍由完整角色装配。
// 不处理本地 API 广播/版本开关入队，不启动夜间 cron，不将远端 payload 直接替换数据库快照。
type WorkerConfigurationLifecycle struct {
	cache       ports.WorkerConfigurationCache
	logging     ports.WorkerLoggingConfiguration
	models      ports.MachineLearningConfiguration
	queues      ports.WorkerQueueConcurrency
	logOverride string
}

// NewWorkerConfigurationLifecycle 借用角色 cache/logging/models/queues，logOverride 为进程环境等级（空表示未覆盖）。
// 构造不读取/写入配置；模型客户端、消费者和资源关闭仍由装配层拥有。
func NewWorkerConfigurationLifecycle(cache ports.WorkerConfigurationCache, logging ports.WorkerLoggingConfiguration, models ports.MachineLearningConfiguration, queues ports.WorkerQueueConcurrency, logOverride string) *WorkerConfigurationLifecycle {
	return &WorkerConfigurationLifecycle{cache, logging, models, queues, logOverride}
}

// Initialize 在 ctx 下强制读取完整配置，按原 -100 优先级先日志/ML，再更新队列并发；不清除刚读取的缓存。
func (s *WorkerConfigurationLifecycle) Initialize(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	config, err := s.cache.WorkerConfiguration(ctx, false)
	if err != nil {
		return err
	}
	if err := s.applyGlobals(ctx, config); err != nil {
		return err
	}
	return s.applyConcurrency(ctx, config)
}

// ServerUpdated 在 ctx 下处理已解码远端 newConfig；原注册顺序是 Queue→SystemConfig 日志/ML→清缓存。
// 任一步错误停止后续步骤，不回滚已经应用的并发/日志设置；原 Version/Notification 非 server 监听器不在此调用。
func (s *WorkerConfigurationLifecycle) ServerUpdated(ctx context.Context, newConfig map[string]any) error {
	if err := s.applyConcurrency(ctx, newConfig); err != nil {
		return err
	}
	if err := s.applyGlobals(ctx, newConfig); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.cache.ClearWorkerConfigurationCache(ctx)
}

// ConfigureGlobals 在ctx下仅应用事件快照的日志/ML阶段；完整角色在原顺序位置显式调用。
// 不读取或失效配置缓存，不调整队列，供原Backup/Library等钩子插入正确注册顺序。
func (s *WorkerConfigurationLifecycle) ConfigureGlobals(ctx context.Context, snapshot map[string]any) error {
	return s.applyGlobals(ctx, snapshot)
}

// ConfigureQueues 在ctx下仅调整事件快照的实际队列并发；此前模块的副作用不因本阶段失败而回滚。
func (s *WorkerConfigurationLifecycle) ConfigureQueues(ctx context.Context, snapshot map[string]any) error {
	return s.applyConcurrency(ctx, snapshot)
}

// applyGlobals 从 config 逐步提取本轮字段；先应用日志，再配置真实 ML 客户端，不克隆或持久化整份事件。
func (s *WorkerConfigurationLifecycle) applyGlobals(ctx context.Context, config map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	settings, err := workerLoggingSettings(config, s.logOverride)
	if err != nil {
		return err
	}
	if err := s.logging.ConfigureWorkerLogging(ctx, settings); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	models, err := workerModelSettings(config)
	if err != nil {
		return err
	}
	if err := s.models.Configure(models); err != nil {
		return err
	}
	return ctx.Err()
}

// workerLoggingSettings 保留环境等级优先；无覆盖且停用时选择 false 语义，不沿用配置中的等级字符串。
func workerLoggingSettings(config map[string]any, override string) (domain.WorkerLogSettings, error) {
	if override != "" {
		return domain.WorkerLogSettings{Enabled: true, Level: override}, nil
	}
	enabled, ok := configValue(config, "logging", "enabled").(bool)
	if !ok {
		return domain.WorkerLogSettings{}, errors.New("invalid worker logging configuration")
	}
	if !enabled {
		return domain.WorkerLogSettings{}, nil
	}
	level, ok := configValue(config, "logging", "level").(string)
	if !ok {
		return domain.WorkerLogSettings{}, errors.New("invalid worker logging level")
	}
	return domain.WorkerLogSettings{Enabled: true, Level: level}, nil
}

// workerModelSettings 提取完整配置中的健康设置，保留 URL 顺序/重复项，不发预测或改变 CLIP 维度。
// 这里只接受配置契约中的布尔、字符串数组和整数字段；完整配置 schema 校验由其读取/更新边界负责。
func workerModelSettings(config map[string]any) (domain.MachineLearningEndpoints, error) {
	enabled, enabledOK := configValue(config, "machineLearning", "enabled").(bool)
	checks, checksOK := configValue(config, "machineLearning", "availabilityChecks", "enabled").(bool)
	urls, urlsOK := configValue(config, "machineLearning", "urls").([]any)
	interval, intervalOK := configValue(config, "machineLearning", "availabilityChecks", "interval").(float64)
	timeout, timeoutOK := configValue(config, "machineLearning", "availabilityChecks", "timeout").(float64)
	if !enabledOK || !checksOK || !urlsOK || !intervalOK || !timeoutOK || math.IsNaN(interval) || math.IsInf(interval, 0) || math.IsNaN(timeout) || math.IsInf(timeout, 0) {
		return domain.MachineLearningEndpoints{}, errors.New("invalid worker machine learning configuration")
	}
	endpoints := make([]string, len(urls))
	for i, value := range urls {
		url, ok := value.(string)
		if !ok {
			return domain.MachineLearningEndpoints{}, errors.New("invalid worker machine learning URL")
		}
		endpoints[i] = url
	}
	// Node 的 setInterval 对非正/超出有符号 32 位的值使用 1ms，不能溢出 Go duration 或等待数十天。
	if interval < 1 || interval > 2147483647 {
		interval = 1
	}
	interval = math.Trunc(interval)
	// AbortSignal.timeout 拒绝负值和超过 uint32 的值，接受的大延时再由 Node 定时器约束为 1ms。
	if timeout < 0 || timeout > 4294967295 || timeout != math.Trunc(timeout) {
		timeout = -1
	} else if timeout < 1 || timeout > 2147483647 {
		timeout = 1
	}
	return domain.MachineLearningEndpoints{Enabled: enabled, URLs: endpoints, AvailabilityEnabled: checks, Interval: time.Duration(interval) * time.Millisecond, Timeout: time.Duration(timeout) * time.Millisecond}, nil
}

// applyConcurrency 沿原 Object.values(QueueName) 顺序逐队列应用，固定串行队列不读取 job 子字段。
// ctx/中途错误停止后续队列，保留已经变更的前缀；禁用队列仍经过原适配器的跳过边界。
func (s *WorkerConfigurationLifecycle) applyConcurrency(ctx context.Context, config map[string]any) error {
	for _, queue := range []string{"thumbnailGeneration", "metadataExtraction", "videoMetadataExtraction", "nikonPairing", "videoConversion", "faceDetection", "facialRecognition", "smartSearch", "duplicateDetection", "backgroundTask", "storageTemplateMigration", "migration", "search", "sidecar", "library", "notifications", "backupDatabase", "ocr", "workflow", "integrityCheck", "editor"} {
		if err := ctx.Err(); err != nil {
			return err
		}
		concurrency := 1
		switch queue {
		case "facialRecognition", "storageTemplateMigration", "duplicateDetection", "backupDatabase", "videoMetadataExtraction":
		default:
			raw := configValue(config, "job", queue, "concurrency")
			if queue == "nikonPairing" && configValue(config, "job", queue) == nil {
				raw = float64(1)
			}
			value, ok := raw.(float64)
			if !ok || value < 1 || value > 9007199254740991 || value != math.Trunc(value) || math.IsNaN(value) || math.IsInf(value, 0) || value > float64(int(^uint(0)>>1)) {
				return errors.New("invalid worker queue concurrency: " + queue)
			}
			concurrency = int(value)
		}
		if err := s.queues.SetWorkerQueueConcurrency(ctx, queue, concurrency); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// SemanticEndpoints 复用 Worker 的可信端点配置，后台补词只在 ML 与 CLIP 同时启用时运行。
func (s *ServerInfo) SemanticEndpoints(ctx context.Context) ([]string, error) {
	cfg, e := s.WorkerConfiguration(ctx, true)
	if e != nil {
		return nil, e
	}
	policy, e := WorkerSmartSearchConfiguration(cfg)
	if e != nil || !policy.Enabled {
		return nil, e
	}
	if policy.ModelName != domain.SemanticModel {
		return nil, errors.New("semantic model mismatch")
	}
	v, e := workerModelSettings(cfg)
	return v.URLs, e
}
