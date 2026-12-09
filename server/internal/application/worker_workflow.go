package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerWorkflow 按原步骤执行真实插件；资产、步骤配置和日志分别提交，失败不撤销已完成步骤。
type WorkerWorkflow struct {
	store   ports.WorkerWorkflowStore
	runtime ports.WorkerWorkflowPluginRuntime
	assets  ports.WorkerWorkflowAssetWriter
	uuid    func() (string, error)
}

// NewWorkerWorkflow 装配 store/runtime/assets 和运行 ID 生成器，不自动装载插件或消费队列。
func NewWorkerWorkflow(store ports.WorkerWorkflowStore, runtime ports.WorkerWorkflowPluginRuntime, assets ports.WorkerWorkflowAssetWriter, uuid func() (string, error)) *WorkerWorkflow {
	return &WorkerWorkflow{store: store, runtime: runtime, assets: assets, uuid: uuid}
}

// LoadWorkerWorkflowPlugins 加载启用插件的普通/宿主两种键；单插件失败沿原 bootstrap 记录后继续。
// 返回所有装载错误供调用方记录，不把坏插件静默描述为成功装载。
func (s *WorkerWorkflow) LoadWorkerWorkflowPlugins(ctx context.Context) []error {
	plugins, err := s.store.WorkerWorkflowPlugins(ctx)
	if err != nil {
		return []error{err}
	}
	var failures []error
	for _, p := range plugins {
		for _, host := range []bool{false, true} {
			needed := false
			for _, m := range p.Methods {
				if m.HostFunctions == host {
					needed = true
					break
				}
			}
			if needed {
				if err = s.runtime.LoadWorkerWorkflowPlugin(ctx, p, host); err != nil {
					slog.ErrorContext(ctx, "Unable to load workflow plugin", "pluginId", p.ID, "plugin", p.Name, "version", p.Version, "hostFunctions", host, "error", err)
					failures = append(failures, err)
				} else {
					slog.InfoContext(ctx, "Loaded workflow plugin", "pluginId", p.ID, "plugin", p.Name, "version", p.Version, "hostFunctions", host)
				}
			}
		}
	}
	return failures
}

// HandleWorkerJob 执行 WorkflowAssetTrigger；读取/推断错误向队列传播，步骤错误按原规则返回 failed。
func (s *WorkerWorkflow) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "workflow" || job.Name != "WorkflowAssetTrigger" {
		return "", errors.New("unsupported worker workflow job")
	}
	var input struct {
		WorkflowID string `json:"workflowId"`
		AssetID    string `json:"assetId"`
		Trigger    string `json:"trigger"`
	}
	if err := json.Unmarshal(job.Data, &input); err != nil {
		return "", err
	}
	run, err := s.store.WorkerWorkflowRun(ctx, input.WorkflowID)
	if err != nil || run == nil {
		return "", err
	}
	for _, step := range run.Steps {
		compatible := false
		for _, kind := range step.Types {
			if kind == "AssetV1" {
				compatible = true
				break
			}
		}
		if !compatible {
			return "", errors.New("Unable to infer workflow event type from steps")
		}
	}
	asset, err := s.store.WorkerWorkflowAsset(ctx, input.AssetID, input.Trigger)
	if err != nil {
		return "", err
	}
	var identity struct {
		OwnerID string `json:"ownerId"`
		ID      string `json:"id"`
	}
	if err = json.Unmarshal(asset, &identity); err != nil {
		return "", err
	}
	runID, err := s.uuid()
	if err != nil {
		return "", err
	}
	for _, step := range run.Steps {
		halted, stepErr := s.step(ctx, *run, step, identity.OwnerID, input.AssetID, input.Trigger, &asset)
		if stepErr != nil {
			slog.ErrorContext(ctx, "Error executing workflow", "workflowId", run.ID, "runId", runID, "stepId", step.ID, "error", stepErr)
			if run.Logging {
				if err = s.store.WorkerWorkflowLog(ctx, run.ID, &step.ID, identity.ID, runID, "error"); err != nil {
					return "", err
				}
			}
			return domain.WorkerJobFailed, nil
		}
		if halted {
			if run.Logging {
				if err = s.store.WorkerWorkflowLog(ctx, run.ID, &step.ID, identity.ID, runID, "halted"); err != nil {
					slog.ErrorContext(ctx, "Error executing workflow", "workflowId", run.ID, "runId", runID, "stepId", step.ID, "error", err)
					// 原 halted 日志处于步骤 try 内，失败后仍须尝试 error 日志；前面的步骤提交不撤销。
					if err = s.store.WorkerWorkflowLog(ctx, run.ID, &step.ID, identity.ID, runID, "error"); err != nil {
						return "", err
					}
					return domain.WorkerJobFailed, nil
				}
			}
			slog.DebugContext(ctx, "Workflow run halted", "workflowId", run.ID, "runId", runID, "stepId", step.ID)
			return "", nil
		}
	}
	if run.Logging {
		if err = s.store.WorkerWorkflowLog(ctx, run.ID, nil, identity.ID, runID, "completed"); err != nil {
			return "", err
		}
	}
	slog.DebugContext(ctx, "Workflow run executed successfully", "workflowId", run.ID, "runId", runID)
	return "", nil
}

// step 构造原 AssetV1 负载，按 changes→重读→config→continue 的顺序提交。
func (s *WorkerWorkflow) step(ctx context.Context, run ports.WorkerWorkflowRun, step ports.WorkerWorkflowStep, owner, assetID, trigger string, asset *json.RawMessage) (bool, error) {
	token, err := s.runtime.SignWorkerWorkflow(owner)
	if err != nil {
		return false, err
	}
	config := step.Config
	if len(config) == 0 || string(config) == "null" {
		config = json.RawMessage(`{}`)
	}
	payload, err := json.Marshal(map[string]any{"trigger": run.Trigger, "type": "AssetV1", "config": config, "workflow": map[string]string{"id": run.ID, "authToken": token, "stepId": step.ID}, "data": map[string]any{"asset": *asset}})
	if err != nil {
		return false, err
	}
	if strings.HasPrefix(step.MethodName, "noop") {
		return false, nil
	}
	raw, err := s.runtime.CallWorkerWorkflowPlugin(ctx, step.PluginID, step.HostFunctions, step.MethodName, payload, step.AllowedHosts)
	if err != nil {
		return false, err
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return false, nil
	}
	var result map[string]json.RawMessage
	if len(raw) > 0 && raw[0] != '{' {
		return false, nil
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		return false, err
	}
	if workerWorkflowTruthy(result["changes"]) {
		var changes map[string]json.RawMessage
		if result["changes"][0] == '{' {
			if err = json.Unmarshal(result["changes"], &changes); err != nil {
				return false, err
			}
		}
		if workerWorkflowTruthy(changes["asset"]) {
			if err = s.assets.WriteWorkerWorkflowAsset(ctx, owner, assetID, changes["asset"]); err != nil {
				return false, err
			}
		}
		*asset, err = s.store.WorkerWorkflowAsset(ctx, assetID, trigger)
		if err != nil {
			return false, err
		}
	}
	if workerWorkflowTruthy(result["config"]) {
		if err = s.store.WorkerWorkflowConfig(ctx, step.ID, result["config"]); err != nil {
			return false, err
		}
	}
	var flow map[string]json.RawMessage
	if len(result["workflow"]) != 0 && result["workflow"][0] == '{' {
		if err = json.Unmarshal(result["workflow"], &flow); err != nil {
			return false, err
		}
	}
	value := flow["continue"]
	if len(value) == 0 || string(value) == "null" {
		return false, nil
	}
	return !workerWorkflowTruthy(value), nil
}

// workerWorkflowTruthy 保留 JSON 可表达的 JavaScript 真值；空数组/对象为 true，null/空串/零为 false。
func workerWorkflowTruthy(raw json.RawMessage) bool {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	default:
		return true
	}
}
