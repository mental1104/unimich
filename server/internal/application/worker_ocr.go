package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"strings"
	"time"
)

// WorkerOCR 迁移两个 OCR 业务主体，借用数据库、共享配置、ML、队列与工作流事件端口。
type WorkerOCR struct {
	store  ports.WorkerOCRStore
	config ports.WorkerOCRConfig
	model  ports.WorkerOCRModel
	jobs   ports.WorkerOCRJobs
	events ports.WorkflowEvents
	clock  func() time.Time
}

// NewWorkerOCR 只组装依赖，不启动扫描；clock 提供毫秒阶段时间，events 执行原 AssetOcrExtracted 工作流触发。
func NewWorkerOCR(store ports.WorkerOCRStore, config ports.WorkerOCRConfig, model ports.WorkerOCRModel, jobs ports.WorkerOCRJobs, events ports.WorkflowEvents, clock func() time.Time) *WorkerOCR {
	return &WorkerOCR{store, config, model, jobs, events, clock}
}

// WorkerOCRPolicy 在 ctx 下读取 cached 指定的完整共享配置，不维护另一套默认值或缓存。
func (s *ServerInfo) WorkerOCRPolicy(ctx context.Context, cached bool) (ports.WorkerOCRPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerOCRPolicy{}, err
	}
	ml, a := configValue(value, "machineLearning", "enabled").(bool)
	enabled, b := configValue(value, "machineLearning", "ocr", "enabled").(bool)
	name, c := configValue(value, "machineLearning", "ocr", "modelName").(string)
	detection, d := configValue(value, "machineLearning", "ocr", "minDetectionScore").(float64)
	recognition, e := configValue(value, "machineLearning", "ocr", "minRecognitionScore").(float64)
	resolution, f := configValue(value, "machineLearning", "ocr", "maxResolution").(float64)
	if !a || !b || !c || !d || !e || !f || math.IsNaN(detection) || math.IsInf(detection, 0) || math.IsNaN(recognition) || math.IsInf(recognition, 0) || math.IsNaN(resolution) || math.IsInf(resolution, 0) {
		return ports.WorkerOCRPolicy{}, errors.New("invalid worker OCR configuration")
	}
	return ports.WorkerOCRPolicy{Enabled: ml && enabled, ModelName: name, MinDetectionScore: detection, MinRecognitionScore: recognition, MaxResolution: resolution}, nil
}

// queueOCRBatch 在 ctx 下先写入 ids 的账本再 addBulk；生产失败逐项尽力标记，不回滚先前批次。
func (s *WorkerOCR) queueOCRBatch(ctx context.Context, ids []string) error {
	if err := s.store.QueueWorkerOCRTasks(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
		return err
	}
	if err := s.jobs.QueueWorkerOCR(ctx, ids); err != nil {
		for _, id := range ids {
			_ = s.store.FailWorkerOCRTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// HandleWorkerJob 在 ctx 下执行原 Ocr/OcrQueueAll，保留配置缓存、强制清空与独立提交的原顺序。
func (s *WorkerOCR) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "ocr" || (job.Name != "Ocr" && job.Name != "OcrQueueAll") {
		return "", errors.New("unsupported worker OCR job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		ID    string `json:"id"`
		Force any    `json:"force"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	policy, err := s.config.WorkerOCRPolicy(ctx, job.Name == "Ocr")
	if err != nil {
		return "", err
	}
	if !policy.Enabled {
		return domain.WorkerJobSkipped, nil
	}
	if job.Name == "OcrQueueAll" {
		force := workerPayloadTruthy(data.Force)
		// 强制扫描先清空全部 OCR；后续流或入队失败不能恢复已经提交的清空。
		if force {
			if err := s.store.DeleteWorkerOCR(ctx); err != nil {
				return "", err
			}
		}
		batch := make([]string, 0, 1000)
		for id, err := range s.store.WorkerOCRAssets(ctx, force) {
			if err != nil {
				return "", err
			}
			batch = append(batch, id)
			if len(batch) == 1000 {
				if err := s.queueOCRBatch(ctx, batch); err != nil {
					return "", err
				}
				batch = make([]string, 0, 1000)
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if len(batch) > 0 {
			if err := s.queueOCRBatch(ctx, batch); err != nil {
				return "", err
			}
		}
		return domain.WorkerJobSuccess, nil
	}
	asset, err := s.store.WorkerOCRAsset(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if asset == nil || asset.PreviewFile == nil || *asset.PreviewFile == "" {
		return domain.WorkerJobFailed, nil
	}
	if asset.Visibility == "hidden" {
		return domain.WorkerJobSkipped, nil
	}
	result, err := s.model.WorkerOCR(ctx, *asset.PreviewFile, policy)
	if err != nil {
		return "", err
	}
	rows, search, err := parseWorkerOCR(result)
	if err != nil {
		return "", err
	}
	// OCR 替换、阶段完成、工作流事件分别提交；后一步失败保留前一步实际结果，供原队列重试。
	if err := s.store.SaveWorkerOCR(ctx, data.ID, rows, search); err != nil {
		return "", err
	}
	if err := s.store.MarkWorkerOCR(ctx, data.ID, s.clock().Truncate(time.Millisecond)); err != nil {
		return "", err
	}
	if err := s.events.Trigger(ctx, asset.OwnerID, data.ID, "AssetOcrExtraction"); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// parseWorkerOCR 保留 text 数组顺序和每项八个坐标；缺少 text 项报错，空结果清除旧搜索行。
func parseWorkerOCR(result ports.WorkerOCRResult) ([]ports.WorkerOCRRow, string, error) {
	rows := make([]ports.WorkerOCRRow, 0, len(result.Text))
	tokens := []string{}
	// 缺少数组项对应原 JS undefined，数据库绑定为 NULL，而不是默默补 0。
	at := func(values []*float64, index int) *float64 {
		if index >= len(values) {
			return nil
		}
		return values[index]
	}
	for i, text := range result.Text {
		if text == nil {
			return nil, "", errors.New("invalid OCR text result")
		}
		offset := i * 8
		rows = append(rows, ports.WorkerOCRRow{X1: at(result.Box, offset), Y1: at(result.Box, offset+1), X2: at(result.Box, offset+2), Y2: at(result.Box, offset+3), X3: at(result.Box, offset+4), Y3: at(result.Box, offset+5), X4: at(result.Box, offset+6), Y4: at(result.Box, offset+7), BoxScore: at(result.BoxScore, i), TextScore: at(result.TextScore, i), Text: *text})
		if token := domain.OCRSearchTokens(*text); token != "" {
			tokens = append(tokens, token)
		}
	}
	return rows, strings.Join(tokens, " "), nil
}

// WorkerOCRWorkflowEvents 对应原 AssetOcrExtracted 的唯一注册监听者，只读取候选并原批次入队。
// 不复用 API 的逐项 Trigger 派发，避免 Redis 失败时产生不同的部分入队边界。
type WorkerOCRWorkflowEvents struct {
	store ports.WorkerOCRWorkflowStore
	jobs  ports.WorkerOCRWorkflowJobs
}

// NewWorkerOCRWorkflowEvents 借用 store/jobs，不创建连接或执行插件；用于组装 OCR 原内部事件。
func NewWorkerOCRWorkflowEvents(store ports.WorkerOCRWorkflowStore, jobs ports.WorkerOCRWorkflowJobs) *WorkerOCRWorkflowEvents {
	return &WorkerOCRWorkflowEvents{store, jobs}
}

// Trigger 在 ctx 下按 owner/trigger 的原顺序查候选，为 assetID 一次 addBulk；错误向 OCR 主体传播。
func (s *WorkerOCRWorkflowEvents) Trigger(ctx context.Context, owner, assetID, trigger string) error {
	ids, err := s.store.WorkflowTriggerIDs(ctx, owner, trigger)
	if err != nil {
		return err
	}
	return s.jobs.QueueWorkerOCRWorkflows(ctx, ids, assetID, trigger)
}
