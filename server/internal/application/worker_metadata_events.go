package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"

	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerMetadataIphoneEvents 仅迁移原引用队列的事件准入，不消费匹配任务、不读媒体、不启动巡检。
// stopping限定本代生命周期；底层资源由装配方在在途事件结束后回收。
type WorkerMetadataIphoneEvents struct {
	store                     ports.WorkerMetadataEventStore
	jobs                      ports.WorkerMetadataReferenceJobs
	enabled                   bool
	library, root, historical string
	stopping                  atomic.Bool
}

// NewWorkerMetadataIphoneEvents 借用store/jobs；enabled必须来自已验证的原角色/开关/历史目录配置。
// 停用时不要求jobs存在；启用时必须提供三项原配置，错误不伪装为正常停用。
func NewWorkerMetadataIphoneEvents(store ports.WorkerMetadataEventStore, jobs ports.WorkerMetadataReferenceJobs, enabled bool, library, root, historical string) (*WorkerMetadataIphoneEvents, error) {
	if store == nil || (enabled && (jobs == nil || library == "" || root == "" || historical == "")) {
		return nil, errors.New("invalid metadata iPhone event dependencies")
	}
	return &WorkerMetadataIphoneEvents{store: store, jobs: jobs, enabled: enabled, library: library, root: root, historical: historical}, nil
}

// Close 阻止本代新事件进入，不暂停/清空引用队列；调用方须先排空事件再关闭共享资源。
func (s *WorkerMetadataIphoneEvents) Close() { s.stopping.Store(true) }

// EnqueueAsset 在ctx下按id执行原准入并入队；原监听器捕获失败交给巡检恢复，不能阻断后续Stack/Thumbnail/Workflow。
func (s *WorkerMetadataIphoneEvents) EnqueueAsset(ctx context.Context, id string) {
	if !s.enabled || s.stopping.Load() {
		return
	}
	row, err := s.store.WorkerMetadataReferenceCandidate(ctx, id, s.library, s.historical+"/", s.root+"/")
	if err == nil && row != nil {
		var generation float64
		generation, err = s.jobs.WorkerMetadataReferenceGeneration(ctx)
		if err == nil {
			err = s.jobs.QueueWorkerMetadataReference(ctx, *row, generation)
		}
	}
	if err != nil {
		slog.Error("Reference enqueue failed; polling will recover")
	}
}

// WorkerMetadataEvents 按原services注册和priority稳定排序串行执行六路监听者，前序可传播错误阻断后序。
// 各依赖必须为实际实现；只有显式停用的原引用/模板分支可以使用原停用策略。
type WorkerMetadataEvents struct {
	store           ports.WorkerMetadataEventStore
	jobs            ports.WorkerMetadataEventJobs
	timeline        *TimelineDates
	references      *WorkerMetadataIphoneEvents
	notifications   ports.WorkerMetadataAssetNotifier
	workflow        *WorkerOCRWorkflowEvents
	templateEnabled bool
}

// NewWorkerMetadataEvents 借用六路真实依赖；templateEnabled来自原停用队列策略，默认停用仍必须投递缩略图。
func NewWorkerMetadataEvents(store ports.WorkerMetadataEventStore, jobs ports.WorkerMetadataEventJobs, timeline *TimelineDates, references *WorkerMetadataIphoneEvents, notifications ports.WorkerMetadataAssetNotifier, workflow *WorkerOCRWorkflowEvents, templateEnabled bool) (*WorkerMetadataEvents, error) {
	if store == nil || jobs == nil || timeline == nil || references == nil || notifications == nil || workflow == nil {
		return nil, errors.New("invalid metadata event dependencies")
	}
	return &WorkerMetadataEvents{store, jobs, timeline, references, notifications, workflow, templateEnabled}, nil
}

// WaitForDiscovery 在调用方停止新元数据事件后等待已触发的异步日期发现，不取消、重试或重新发起扫描。
// 必须在关闭借用的TimelineDates/数据库/Redis之前调用；不能与新事件入口并发使用。
func (s *WorkerMetadataEvents) WaitForDiscovery() { s.timeline.work.Wait() }

// WorkerMetadataExtracted 只在ctx下处理本地元数据事件；asset来自已完成提取快照，source保留缺失/null/字符串。
// Timeline异步合并发现、iPhone自行捕获错误，然后依次RAW、模板/缩略图与工作流；不以并行改变事件顺序。
func (s *WorkerMetadataEvents) WorkerMetadataExtracted(ctx context.Context, asset ports.WorkerMetadataAsset, source json.RawMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if asset.ID != "" && s.timeline.queue.Enabled() {
		// 首次接入可能先保护原片、后提取出日期。复核只更新日期账本，不影响其余监听者。
		if asset.Type == "IMAGE" {
			if err := s.timeline.store.RecheckProtectedDate(ctx, asset.ID); err != nil {
				slog.Error("Timeline protected date recheck failed", "asset_id", asset.ID, "error", err)
			}
		}
		s.timeline.requestReconciliation()
	}
	s.references.EnqueueAsset(ctx, asset.ID)
	var sourceText string
	_ = json.Unmarshal(source, &sourceText)
	// NotificationService位于iPhone之后、Stack之前；它只对sidecar-write加载原完整通知关系。
	if sourceText == "sidecar-write" {
		if err := s.notifications.WorkerMetadataAssetUpdated(ctx, asset.ID, asset.OwnerID); err != nil {
			return err
		}
	}
	if sourceText != "sidecar-write" {
		stackable, err := s.store.WorkerMetadataStackableImage(ctx, asset.ID)
		if err != nil {
			return err
		}
		if stackable {
			// 原JobRepository生产端未登记RAW阶段；只有执行端JobService处理RAW账本，不能在这里补queued。
			if err := s.jobs.QueueWorkerMetadataRawPair(ctx, asset.ID, asset.OwnerID); err != nil {
				return err
			}
		}
	}
	// 零轨道保留入库与模板事件，直接记录跳过，避免重复解码。
	if asset.NoMediaStreams {
		if err := s.store.MarkEmptyMedia(ctx, asset.ID); err != nil {
			return err
		}
	}
	if s.templateEnabled {
		if err := s.jobs.QueueWorkerMetadataTemplate(ctx, asset.ID, source); err != nil {
			return err
		}
	} else if !asset.NoMediaStreams {
		if err := s.store.QueueWorkerMetadataEventTask(ctx, asset.ID, "thumbnail-generation"); err != nil {
			return err
		}
		if err := s.jobs.QueueWorkerMetadataThumbnail(ctx, asset.ID, source); err != nil {
			_ = s.store.FailWorkerMetadataEventTask(ctx, asset.ID, "thumbnail-generation", err)
			return err
		}
	}
	if sourceText == "sidecar-write" {
		return nil
	}
	return s.workflow.Trigger(ctx, asset.OwnerID, asset.ID, "AssetMetadataExtraction")
}

var _ ports.WorkerMetadataExtractedEvents = (*WorkerMetadataEvents)(nil)
