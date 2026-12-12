package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerExecution 复用原 JobService.onJobRun 的执行顺序，不拥有具体处理器、数据库或事件连接。
// 装配层必须注入已验证的真实实现；此类本身不注册队列，也不启动后台扫描。
type WorkerExecution struct {
	handler ports.WorkerJobHandler
	events  ports.WorkerJobEvents
	ledger  ports.WorkerTaskLedger
	next    ports.WorkerJobFollowUp
}

// NewWorkerExecution 借用 handler/events/ledger/next，生命周期由进程装配层管理。
func NewWorkerExecution(handler ports.WorkerJobHandler, events ports.WorkerJobEvents, ledger ports.WorkerTaskLedger, next ports.WorkerJobFollowUp) *WorkerExecution {
	return &WorkerExecution{handler: handler, events: events, ledger: ledger, next: next}
}

// isPipelineWorkerQueue 精确保留原 PIPELINE_QUEUES 的范围，普通后台任务继续使用原吞错规则。
func isPipelineWorkerQueue(queue string) bool {
	switch queue {
	case "library", "metadataExtraction", "videoMetadataExtraction", "thumbnailGeneration", "nikonPairing", "sidecar", "smartSearch", "faceDetection", "facialRecognition", "duplicateDetection", "ocr", "editor":
		return true
	}
	return false
}

// workerTaskReference 从原任务名及 id ?? assetId 提取阶段；空 id 不回退至 assetId。
// 非资产任务不解析 payload；元数据总是尝试开始记账，缺失 ID 的数据库错误交给原错误路径。
func workerTaskReference(job ports.QueuedJob) (domain.WorkerTaskRef, bool, error) {
	stage := ""
	switch job.Name {
	case "AssetExtractMetadata":
		stage = "metadata-extraction"
	case "AssetGenerateThumbnails":
		stage = "thumbnail-generation"
	case "AssetDetectFaces":
		stage = "face-detection"
	case "SmartSearch":
		stage = "smart-search"
	case "Ocr":
		stage = "ocr"
	case "AssetDetectDuplicates":
		stage = "duplicate-detection"
	case "AssetStackNikonPair":
		stage = "raw-pairing"
	case "AssetEncodeVideo":
		stage = "video-encoding"
	default:
		return domain.WorkerTaskRef{}, false, nil
	}
	var data struct {
		ID      *string `json:"id"`
		AssetID *string `json:"assetId"`
	}
	if len(job.Data) > 0 {
		if err := json.Unmarshal(job.Data, &data); err != nil {
			return domain.WorkerTaskRef{}, false, err
		}
	}
	id := ""
	if data.ID != nil {
		id = *data.ID
	} else if data.AssetID != nil && stage != "metadata-extraction" {
		id = *data.AssetID
	}
	return domain.WorkerTaskRef{AssetID: id, Stage: stage}, id != "" || stage == "metadata-extraction", nil
}

// Run 在 ctx 下执行一次原任务：Start→记账→处理器→Success→终态→后续→Complete。
// 流水线错误参与有界重试；非流水线错误在 JobError 之后吞掉。Complete 失败像 JS finally 一样覆盖先前错误。
func (s *WorkerExecution) Run(ctx context.Context, job ports.QueuedJob) (result error) {
	defer func() {
		if err := s.events.JobCompleted(ctx, job); err != nil {
			result = err
		}
	}()
	err := s.attempt(ctx, job)
	if err == nil {
		return nil
	}
	task, tracked, referenceErr := workerTaskReference(job)
	if referenceErr == nil && tracked {
		var permanent *domain.UnrecoverableJobError
		attempt, maxAttempts := job.Attempt, job.MaxAttempts
		if attempt < 1 {
			attempt = 1
		}
		if maxAttempts < 1 {
			maxAttempts = 1
		}
		retrying := task.Stage != "metadata-extraction" && !errors.As(err, &permanent) && attempt < maxAttempts
		if ledgerErr := s.ledger.FailWorkerTask(ctx, task, err, retrying); ledgerErr != nil {
			slog.Error("Failed to persist worker task failure", "job", job.Name, "error", ledgerErr)
		}
	}
	if eventErr := s.events.JobErrored(ctx, job, err); eventErr != nil {
		return eventErr
	}
	if isPipelineWorkerQueue(job.Queue) {
		return err
	}
	return nil
}

// attempt 执行 try 主线；元数据完成由原业务处理器负责，其他资产阶段只在 success/skipped 时结束。
func (s *WorkerExecution) attempt(ctx context.Context, job ports.QueuedJob) error {
	if err := s.events.JobStarted(ctx, job); err != nil {
		return err
	}
	task, tracked, err := workerTaskReference(job)
	if err != nil {
		return err
	}
	if tracked {
		if err := s.ledger.StartWorkerTask(ctx, task); err != nil {
			return err
		}
	}
	outcome, err := s.handler.HandleWorkerJob(ctx, job)
	if err != nil {
		return err
	}
	if outcome == domain.WorkerJobFailed && isPipelineWorkerQueue(job.Queue) {
		return &domain.UnrecoverableJobError{Message: "Job handler returned failed: " + job.Name}
	}
	ledgerOutcome := outcome
	if outcome == domain.WorkerJobNoStreams && task.Stage == "thumbnail-generation" {
		outcome = domain.WorkerJobSkipped
	}
	if err := s.events.JobSucceeded(ctx, job, outcome); err != nil {
		return err
	}
	if outcome != domain.WorkerJobSuccess && outcome != domain.WorkerJobSkipped {
		return nil
	}
	if tracked && task.Stage != "metadata-extraction" {
		if err := s.ledger.FinishWorkerTask(ctx, task, ledgerOutcome); err != nil {
			return err
		}
	}
	return s.next.AfterWorkerJob(ctx, job, outcome)
}
