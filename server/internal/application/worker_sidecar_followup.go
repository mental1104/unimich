package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// WorkerSidecarFollowUp 实现原 JobService.onDone 的 sidecar 分支；账本写入和 Redis 生产保持两个提交边界。
type WorkerSidecarFollowUp struct {
	store ports.WorkerSidecarFollowUpStore
	jobs  ports.WorkerSidecarMetadataJobs
	clock func() time.Time
}

// NewWorkerSidecarFollowUp 借用 store/jobs/clock，不在构造时读取资产或产生任务；clock 应返回当前进程时刻。
func NewWorkerSidecarFollowUp(store ports.WorkerSidecarFollowUpStore, jobs ports.WorkerSidecarMetadataJobs, clock func() time.Time) *WorkerSidecarFollowUp {
	return &WorkerSidecarFollowUp{store, jobs, clock}
}

// AfterWorkerJob 在 ctx 下处理 success/skipped；Check 继承原 data，Write 只保留 id/source，然后覆盖实际类型和 force。
// 无后续分支的 QueueAll 直接返回；其他任务不能误用此适配器。入队失败尽力标记账本失败，原错误始终返回。
func (s *WorkerSidecarFollowUp) AfterWorkerJob(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if job.Queue != "sidecar" {
		return errors.New("unsupported sidecar follow-up queue")
	}
	if outcome != domain.WorkerJobSuccess && outcome != domain.WorkerJobSkipped {
		return nil
	}
	if job.Name == "SidecarQueueAll" {
		return nil
	}
	if job.Name != "SidecarCheck" && job.Name != "SidecarWrite" {
		return errors.New("unsupported sidecar follow-up job")
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return err
	}
	var id string
	if err := json.Unmarshal(data["id"], &id); err != nil {
		return err
	}
	assetType, err := s.store.WorkerSidecarAssetType(ctx, id)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	payload := data
	if job.Name == "SidecarWrite" {
		payload = map[string]json.RawMessage{"id": data["id"], "source": json.RawMessage(`"sidecar-write"`)}
	}
	delete(payload, "assetType")
	if assetType != nil {
		raw, err := json.Marshal(*assetType)
		if err != nil {
			return err
		}
		payload["assetType"] = raw
	}
	payload["force"] = json.RawMessage("true")
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := s.store.QueueWorkerSidecarMetadata(ctx, id, s.clock().Truncate(time.Millisecond)); err != nil {
		return err
	}
	if err := s.jobs.QueueWorkerSidecarMetadataTask(ctx, id, raw, assetType); err != nil {
		// 原 queueAll 在 Redis 派发失败后 allSettled 标记 metadata failed；不让标记失败覆盖派发错误。
		_ = s.store.FailWorkerSidecarMetadata(ctx, id, err)
		return err
	}
	return ctx.Err()
}
