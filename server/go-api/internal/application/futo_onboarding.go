package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// FutoOnboarding 管理恢复密钥、引导确认与本代真实启动结果；不将 Immich 登录当作独立云登录。
type FutoOnboarding struct {
	parent      context.Context
	store       ports.FutoOnboardingStore
	telemetry   ports.FutoBootstrapTelemetry
	bootstrap   *FutoBootstrap
	jobs        *FutoJobs
	support     *FutoSupport
	development bool
	reset       func(context.Context) error
}

// NewFutoOnboarding 注入进程 parent、原 store/telemetry、实际 bootstrap/jobs 与支持模式 support；构造时不读写密钥。
func NewFutoOnboarding(parent context.Context, store ports.FutoOnboardingStore, telemetry ports.FutoBootstrapTelemetry, bootstrap *FutoBootstrap, jobs *FutoJobs, support *FutoSupport) *FutoOnboarding {
	return &FutoOnboarding{parent: parent, store: store, telemetry: telemetry, bootstrap: bootstrap, jobs: jobs, support: support}
}

// ReportError 显式请求上报本代启动错误，不读取 DTO 或变更遥测同意；出站失败不改变受理结果。
func (s *FutoOnboarding) ReportError() {
	s.telemetry.BootstrapErrorTelemetry(s.bootstrap.ErrorReport())
}

// SetDevelopmentReset 仅在装配阶段绑定原环境开关和真实重建操作；运行期间不得修改回调。
func (s *FutoOnboarding) SetDevelopmentReset(enabled bool, reset func(context.Context) error) {
	s.development, s.reset = enabled, reset
}

// ResetDevelopment 在 ctx 下执行原开发重置；生产环境先拒绝，绝不清空备份状态或轮换已有密钥。
func (s *FutoOnboarding) ResetDevelopment(ctx context.Context) error {
	if !s.development {
		return &domain.Fault{Kind: domain.Invalid, Message: "Not in development mode"}
	}
	if s.reset == nil {
		return &domain.Fault{Kind: domain.Internal, Message: "Internal Server Error"}
	}
	return s.reset(ctx)
}

// SupportStatus 在 ctx 下读取实际支持配置和云功能位；原权限由 HTTP 外层执行。
func (s *FutoOnboarding) SupportStatus(ctx context.Context) (map[string]any, error) {
	return s.support.Get(ctx)
}

// UpdateSupport 在 ctx 对应请求下保存经 DTO 校验的设置，不修改遥测 opt-in。
func (s *FutoOnboarding) UpdateSupport(ctx context.Context, dto domain.FutoSupportSettings) (map[string]any, error) {
	return s.support.Update(ctx, dto)
}

// Status 在 ctx 下读取本代实际启动状态和原行存在标志；正常 Immich 装配未启用 requireSession，云登录两个标志均为 false。
// 先查询默认云配置以保留原失败边界；非 ready 时不读取其他引导状态，不执行云探测。
func (s *FutoOnboarding) Status(ctx context.Context) (map[string]any, error) {
	status, detail := s.bootstrap.Snapshot()
	cloud, e := s.store.FutoBackend(ctx, "d0368cdd-39ae-40e1-91d6-d81815c65c7e")
	if e != nil {
		return nil, e
	}
	if cloud != nil {
		if _, e = repositoryBackendConfig(cloud.Configuration); e != nil {
			return nil, e
		}
	}
	out := map[string]any{"status": status, "hasTelemetry": "none", "requiresAuthentication": false, "isAuthenticated": false, "hasOnboardedKey": false, "hasBackend": false, "hasBackup": false, "hasSchedule": false, "hasSkippedExtraConfig": false}
	if status != "ready" {
		if detail != "" {
			out["error"] = detail
		}
		return out, nil
	}
	backends, e := s.store.FutoBackends(ctx)
	if e != nil {
		return nil, e
	}
	for _, row := range backends {
		if _, e = repositoryBackendConfig(row.Configuration); e != nil {
			return nil, e
		}
	}
	repositories, e := s.store.FutoRepositories(ctx)
	if e != nil {
		return nil, e
	}
	schedules, e := s.store.FutoSchedules(ctx)
	if e != nil {
		return nil, e
	}
	out["hasBackend"], out["hasBackup"], out["hasSchedule"] = len(backends) > 0, len(repositories) > 0, len(schedules) > 0
	for _, flag := range []struct {
		key   domain.FutoOnboardingKey
		field string
	}{{domain.FutoTelemetryConsent, "hasTelemetry"}, {domain.FutoKeyConfirmed, "hasOnboardedKey"}, {domain.FutoExtraSkipped, "hasSkippedExtraConfig"}} {
		present, e := s.store.HasFutoOnboardingConfig(ctx, flag.key)
		if e != nil {
			return nil, e
		}
		if flag.key == domain.FutoTelemetryConsent {
			if present {
				out[flag.field] = "full"
			}
		} else {
			out[flag.field] = present
		}
	}
	// 原 getActive 优先本代内存中的恢复点，尤其覆盖数据库已经替换而账本尚未持久化的窗口。
	id := s.jobs.activeRestorePointID()
	if id == "" {
		id, e = s.store.FutoOnboardingRestoreJob(ctx)
		if e != nil {
			return nil, e
		}
	}
	if id != "" {
		out["restoreJobId"] = id
	}
	return out, nil
}

// RecoveryKey 在 ctx 下返回原 key 的公开包装；缺失行/null 原值报错，缺少 key 属性则省略恢复字段。
// 只允许已通过管理员/all 的调用者使用，返回的秘密不得进入日志、测试证据或 URL。
func (s *FutoOnboarding) RecoveryKey(ctx context.Context) (json.RawMessage, error) {
	ctx, release := s.operationContext(ctx)
	defer release()

	raw, e := s.store.FutoOnboardingConfig(ctx, domain.FutoRecoveryKey)
	if e != nil {
		return nil, e
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, errors.New("backup recovery configuration unavailable")
	}
	out := map[string]json.RawMessage{}
	if raw[0] == '{' {
		var object map[string]json.RawMessage
		if e = json.Unmarshal(raw, &object); e != nil {
			return nil, e
		}
		if value, ok := object["key"]; ok {
			out["recoveryKey"] = value
		}
	}
	return domain.FutoJSON(out)
}

// ImportRecoveryKey 在 ctx 下原样覆盖 key；原 DTO 只要求字符串，不额外限制 hex、空值或重置确认标志。
func (s *FutoOnboarding) ImportRecoveryKey(ctx context.Context, key string) error {
	ctx, release := s.operationContext(ctx)
	defer release()

	raw, e := domain.FutoJSON(map[string]string{"key": key})
	if e != nil {
		return e
	}
	return s.store.SetFutoOnboardingConfig(ctx, domain.FutoRecoveryKey, raw)
}

// ConfirmKey 在 ctx 下写入原确认标志；重复调用仍覆盖完整原值，不读取或生成密钥。
func (s *FutoOnboarding) ConfirmKey(ctx context.Context) error {
	ctx, release := s.operationContext(ctx)
	defer release()

	return s.store.SetFutoOnboardingConfig(ctx, domain.FutoKeyConfirmed, json.RawMessage(`{"isOnboarded":true}`))
}

// SkipExtra 在 ctx 下保存原跳过标志；不改变实际仓库、计划或其他必需引导步骤。
func (s *FutoOnboarding) SkipExtra(ctx context.Context) error {
	ctx, release := s.operationContext(ctx)
	defer release()

	return s.store.SetFutoOnboardingConfig(ctx, domain.FutoExtraSkipped, json.RawMessage(`{"isSkipped":true}`))
}

// EnableTelemetry 在 ctx 下先保存原 full 同意，再异步提交原同意事件；网络失败不回滚配置。
func (s *FutoOnboarding) EnableTelemetry(ctx context.Context) error {
	ctx, release := s.operationContext(ctx)
	defer release()

	if e := s.store.SetFutoOnboardingConfig(ctx, domain.FutoTelemetryConsent, json.RawMessage(`{"level":"full"}`)); e != nil {
		return e
	}
	s.telemetry.RepositoryTelemetry("Telemetry consent granted", map[string]any{})
	return nil
}

// ContinueRestore 在 ctx 下先读取再删除原等待键；保留原非事务边界及 nullish 默认 false，不触发恢复操作。
func (s *FutoOnboarding) ContinueRestore(ctx context.Context) (json.RawMessage, error) {
	ctx, release := s.operationContext(ctx)
	defer release()

	raw, e := s.store.FutoOnboardingConfig(ctx, domain.FutoRestoreContinue)
	if e != nil {
		return nil, e
	}
	if e = s.store.DeleteFutoOnboardingConfig(ctx, domain.FutoRestoreContinue); e != nil {
		return nil, e
	}
	value := json.RawMessage(`false`)
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' {
		var object map[string]json.RawMessage
		if e = json.Unmarshal(raw, &object); e != nil {
			return nil, e
		}
		if candidate, ok := object["databaseRestored"]; ok && !bytes.Equal(bytes.TrimSpace(candidate), []byte("null")) {
			value = candidate
		}
	}
	return domain.FutoJSON(map[string]json.RawMessage{"databaseRestored": value})
}

// operationContext 保留请求追踪值，但原已受理的配置写入不因 HTTP 断开而中止；进程 parent 取消则终止。
// 返回的 release 必须由调用者 defer，以解除取消回调并释放资源。
func (s *FutoOnboarding) operationContext(request context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	stop := context.AfterFunc(s.parent, cancel)
	if s.parent.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}
