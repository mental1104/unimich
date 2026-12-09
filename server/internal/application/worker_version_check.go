package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerVersionCheck 保留原非生产/停用/50秒节流、读取发布、先保存再广播及业务异常返回 failed 的顺序。
type WorkerVersionCheck struct {
	production bool
	config     ports.WorkerVersionConfiguration
	store      ports.WorkerVersionState
	source     ports.WorkerVersionSource
	rules      ports.WorkerVersionRules
	events     ports.WorkerVersionEvents
	clock      func() time.Time
}

// NewWorkerVersionCheck 借用角色内共享 config/store/source/events 与 clock，environment 仅 production 执行。
// 不启动 cron、不写升级历史或触发系统升级，完整 worker 生命周期需另行接入。
func NewWorkerVersionCheck(environment string, config ports.WorkerVersionConfiguration, store ports.WorkerVersionState, source ports.WorkerVersionSource, rules ports.WorkerVersionRules, events ports.WorkerVersionEvents, clock func() time.Time) *WorkerVersionCheck {
	return &WorkerVersionCheck{environment == "production", config, store, source, rules, events, clock}
}

// WorkerVersionPolicy 读取 withCache=true 的角色完整配置，只提取版本检查开关及 stable/releaseCandidate。
func (s *ServerInfo) WorkerVersionPolicy(ctx context.Context) (ports.WorkerVersionPolicy, error) {
	config, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return ports.WorkerVersionPolicy{}, err
	}
	enabled, ok := configValue(config, "newVersionCheck", "enabled").(bool)
	channel, channelOK := configValue(config, "newVersionCheck", "channel").(string)
	if !ok || !channelOK || (channel != "stable" && channel != "releaseCandidate") {
		return ports.WorkerVersionPolicy{}, errors.New("invalid worker version check configuration")
	}
	return ports.WorkerVersionPolicy{Enabled: enabled, Channel: channel}, nil
}

// HandleWorkerJob 仅处理 backgroundTask/VersionCheck；普通异常返回 failed,nil，保留原处理器内部 catch。
// ctx 真正取消必须传播，不能将 worker Abort 伪装成业务 failed 后确认任务。
func (s *WorkerVersionCheck) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "VersionCheck" {
		return "", errors.New("unsupported worker version check job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	outcome, err := s.run(ctx)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		slog.Warn("Unable to run version check", "error", err)
		return domain.WorkerJobFailed, nil
	}
	return outcome, nil
}

// run 执行原业务步骤；网络结束后才读取 checkedAt，元数据写入后才进行严格版本 DTO 解析和通知。
func (s *WorkerVersionCheck) run(ctx context.Context) (domain.WorkerJobOutcome, error) {
	if !s.production {
		return domain.WorkerJobSkipped, nil
	}
	slog.Debug("Running version check")
	policy, err := s.config.WorkerVersionPolicy(ctx)
	if err != nil {
		return "", err
	}
	if !policy.Enabled {
		return domain.WorkerJobSkipped, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	raw, err := s.store.ReadWorkerVersionState(ctx)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var metadata map[string]json.RawMessage
	if len(raw) > 0 && raw[0] == '{' {
		if err := json.Unmarshal(raw, &metadata); err != nil {
			return "", err
		}
	}
	if domain.JSONTruthy(metadata["checkedAt"]) {
		now := s.clock().Truncate(time.Millisecond)
		if previous, valid := workerVersionLastCheck(metadata["checkedAt"], now); valid && now.Sub(previous) < 50*time.Second {
			return domain.WorkerJobSkipped, nil
		}
	}
	release, err := s.source.LatestWorkerRelease(ctx, policy.Channel)
	if err != nil {
		return "", err
	}
	if release.Null {
		return "", errors.New("Cannot destructure release response as it is null")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	checkedAt := s.clock().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	value := struct {
		CheckedAt string          `json:"checkedAt"`
		Version   json.RawMessage `json:"releaseVersion,omitempty"`
	}{checkedAt, release.Version}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if err := s.store.SaveWorkerVersionState(ctx, encoded); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	available, err := s.rules.WorkerReleaseAvailable(ctx, policy.Channel, release.Version)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !available {
		return domain.WorkerJobSuccess, nil
	}
	if err := json.Unmarshal(encoded, &metadata); err != nil {
		return "", err
	}
	notification, err := releaseEvent(policy.Channel, metadata)
	if err != nil {
		return "", err
	}
	// 可用性只取原 intersects 结果；现有 DTO 复用版本字段与 diff 分类，不再做第二次可用性判断。
	notification.IsAvailable = available
	if notification.IsAvailable {
		slog.Info("Found new release", "release_version", string(release.Version), "published_at", string(release.PublishedAt))
		if err := s.events.NotifyWorkerNewRelease(ctx, *notification); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}
