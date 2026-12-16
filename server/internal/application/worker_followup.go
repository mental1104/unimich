package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"

	"github.com/mental1104/immich/server/internal/adapters/metadata"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerFollowUp 迁移完整JobService.onDone；只借用已装配的侧车、SQL、生产端和原房间通知。
// encodeEnabled是原默认禁用策略的结果，experimentalHLS保留HLS模式不投离线转码的原行为。
type WorkerFollowUp struct {
	pairing                        *WorkerMetadataEvents
	store                          ports.WorkerFollowUpStore
	jobs                           ports.WorkerFollowUpJobs
	events                         ports.WorkerFollowUpEvents
	sidecar                        ports.WorkerJobFollowUp
	encodeEnabled, experimentalHLS bool
}

// NewWorkerFollowUp 验证四个真实依赖齐备，不启动任务或事件；返回对象不拥有它们的生命周期。
func NewWorkerFollowUp(store ports.WorkerFollowUpStore, jobs ports.WorkerFollowUpJobs, events ports.WorkerFollowUpEvents, sidecar ports.WorkerJobFollowUp, encodeEnabled, experimentalHLS bool) (*WorkerFollowUp, error) {
	if store == nil || jobs == nil || events == nil || sidecar == nil {
		return nil, errors.New("complete worker follow-up dependencies required")
	}
	return &WorkerFollowUp{store: store, jobs: jobs, events: events, sidecar: sidecar, encodeEnabled: encodeEnabled, experimentalHLS: experimentalHLS}, nil
}

// EnablePhotoPairReview 在新照片预览就绪后使用原稳定作业 ID 复核视觉候选。
func (s *WorkerFollowUp) EnablePhotoPairReview(events *WorkerMetadataEvents) { s.pairing = events }

// workerFollowUpFields 仅取原data对象字段；缺失/null/数组保留JS属性读取为空的边界，原负载本身仍用于派发。
func workerFollowUpFields(raw json.RawMessage) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	return fields
}

// workerFollowUpText 读取原字符串属性，不把对象/数字强制变成资产ID或收件人。
func workerFollowUpText(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

// workerFollowUpStage 映射原生产端六个资产阶段，不能把RAW或模板自行纳入生产账本。
func workerFollowUpStage(name string) string {
	switch name {
	case "AssetGenerateThumbnails":
		return "thumbnail-generation"
	case "SmartSearch":
		return "smart-search"
	case "AssetDetectFaces":
		return "face-detection"
	case "Ocr":
		return "ocr"
	case "AssetEncodeVideo":
		return "video-encoding"
	case "AssetDetectDuplicates":
		return "duplicate-detection"
	}
	return ""
}

// dispatch 在ctx下先完成全部阶段queued独立提交，再派发原完整负载；Redis失败后尽力标失败，不覆盖原错误。
// 阶段提交像原Promise.all一样全部启动并收束；不因首个错误取消其它已经开始的提交。
func (s *WorkerFollowUp) dispatch(ctx context.Context, jobs []ports.QueuedJob) error {
	type group struct {
		stage string
		ids   []string
	}
	groups := []group{}
	for _, job := range jobs {
		fields := workerFollowUpFields(job.Data)
		id := workerFollowUpText(fields["id"])
		if _, exists := fields["id"]; !exists || string(fields["id"]) == "null" {
			id = workerFollowUpText(fields["assetId"])
		}
		stage := workerFollowUpStage(job.Name)
		if stage == "" || id == "" {
			continue
		}
		index := -1
		for i, g := range groups {
			if g.stage == stage {
				index = i
				break
			}
		}
		if index < 0 {
			groups = append(groups, group{stage: stage})
			index = len(groups) - 1
		}
		groups[index].ids = append(groups[index].ids, id)
	}
	var pending sync.WaitGroup
	var mu sync.Mutex
	var first error
	for _, g := range groups {
		pending.Add(1)
		go func() {
			defer pending.Done()
			if err := s.store.QueueWorkerFollowUpTasks(ctx, g.stage, g.ids); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	if first != nil {
		return first
	}
	if err := s.jobs.QueueWorkerFollowUps(ctx, jobs); err != nil {
		for _, g := range groups {
			pending.Add(1)
			go func() { defer pending.Done(); _ = s.store.FailWorkerFollowUpTasks(ctx, g.stage, g.ids, err) }()
		}
		pending.Wait()
		return err
	}
	return nil
}

// workerFollowUpReadyAsset 映射原编辑/上传V2共享字段，不增加owner/stack关系或将数据库内部哈希发给在线副本。
func workerFollowUpReadyAsset(a domain.AssetDetail, stack *string) map[string]any {
	var thumb, deleted any
	if a.Thumbhash != nil {
		thumb = base64.StdEncoding.EncodeToString(a.Thumbhash)
	}
	if a.DeletedAt != nil {
		deleted = workerMetadataEventDate(*a.DeletedAt)
	}
	return map[string]any{"id": a.ID, "ownerId": a.OwnerID, "originalFileName": a.OriginalName, "thumbhash": thumb, "checksum": base64.StdEncoding.EncodeToString(a.Hash), "fileCreatedAt": workerMetadataEventDate(a.FileCreatedAt), "fileModifiedAt": workerMetadataEventDate(a.FileModifiedAt), "createdAt": workerMetadataEventDate(a.CreatedAt), "localDateTime": workerMetadataEventDate(a.LocalDateTime), "duration": a.Duration, "type": a.Type, "deletedAt": deleted, "isFavorite": a.Favorite, "visibility": a.Visibility, "livePhotoVideoId": a.LivePhotoVideoID, "stackId": stack, "libraryId": a.LibraryID, "width": a.Width, "height": a.Height, "isEdited": a.Edited}
}

// workerFollowUpReadyExif 保留原V2的全部EXIF字段；两个显式new Date字段转换为UTC毫秒，其他JSON值不重写。
func workerFollowUpReadyExif(exif map[string]any) map[string]any {
	result := map[string]any{}
	for _, key := range []string{"assetId", "description", "exifImageWidth", "exifImageHeight", "fileSizeInByte", "orientation", "dateTimeOriginal", "modifyDate", "timeZone", "latitude", "longitude", "projectionType", "city", "state", "country", "make", "model", "lensModel", "fNumber", "focalLength", "iso", "exposureTime", "profileDescription", "rating", "fps"} {
		result[key] = exif[key]
	}
	for _, key := range []string{"dateTimeOriginal", "modifyDate"} {
		value, _ := exif[key].(string)
		result[key] = nil
		if parsed, ok := metadata.ParseWorkerMetadataDate(value, "UTC"); ok {
			result[key] = workerMetadataEventDate(parsed.Value)
		}
	}
	return result
}

// AfterWorkerJob 在ctx下执行原success/skipped后续；只有缩略图与智能搜索明确要求success。
// 未列出的任务沿原onDone无default路径结束；错误由WorkerExecution按原流水线规则处理。
func (s *WorkerFollowUp) AfterWorkerJob(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if outcome != domain.WorkerJobSuccess && outcome != domain.WorkerJobSkipped {
		return nil
	}
	fields := workerFollowUpFields(job.Data)
	id := workerFollowUpText(fields["id"])
	switch job.Name {
	case "SidecarCheck", "SidecarWrite":
		return s.sidecar.AfterWorkerJob(ctx, job, outcome)
	case "StorageTemplateMigrationSingle":
		source := workerFollowUpText(fields["source"])
		if source == "upload" || source == "copy" {
			return s.dispatch(ctx, []ports.QueuedJob{{Name: "AssetGenerateThumbnails", Data: job.Data}})
		}
	case "PersonGenerateThumbnail":
		payload := fields["personGroupId"]
		if len(payload) == 0 {
			payload = json.RawMessage("null")
		}
		return s.events.SendWorkerFollowUp(ctx, workerFollowUpText(fields["ownerId"]), "on_person_thumbnail", payload)
	case "AssetEditThumbnailGeneration":
		asset, err := s.store.WorkerFollowUpAsset(ctx, id)
		if err != nil {
			return err
		}
		edits, err := s.store.WorkerFollowUpEdits(ctx, id)
		if err != nil {
			return err
		}
		if asset == nil {
			return nil
		}
		payload, err := json.Marshal(map[string]any{"asset": workerFollowUpReadyAsset(asset.Asset, asset.StackID), "edit": edits})
		if err != nil {
			return err
		}
		if err = s.events.SendWorkerFollowUp(ctx, asset.Asset.OwnerID, "AssetEditReadyV2", payload); err != nil {
			return err
		}
		if outcome != domain.WorkerJobSuccess {
			return nil
		}
		return s.dispatch(ctx, []ports.QueuedJob{{Name: "SmartSearch", Data: job.Data}})
	case "AssetGenerateThumbnails":
		if outcome != domain.WorkerJobSuccess {
			return nil
		}
		upload, err := s.store.WorkerFollowUpUpload(ctx, id)
		if err != nil || upload == nil {
			return err
		}
		jobs := []ports.QueuedJob{{Name: "SmartSearch", Data: job.Data}, {Name: "AssetDetectFaces", Data: job.Data}, {Name: "Ocr", Data: job.Data}}
		if upload.View.Asset.Type == "VIDEO" && s.encodeEnabled && !s.experimentalHLS {
			jobs = append(jobs, ports.QueuedJob{Name: "AssetEncodeVideo", Data: job.Data})
		}
		if err = s.dispatch(ctx, jobs); err != nil {
			return err
		}
		a := upload.View.Asset
		if a.Visibility != "timeline" && a.Visibility != "archive" {
			return nil
		}
		source := workerFollowUpText(fields["source"])
		if s.pairing != nil && a.Type == "IMAGE" && (source == "upload" || source == "import" || source == "library" || source == "copy") {
			if err = s.pairing.jobs.QueueWorkerMetadataRawPair(ctx, id, a.OwnerID); err != nil {
				_ = s.pairing.store.FailWorkerMetadataEventTask(ctx, id, "raw-pairing", err)
			}
		}
		// 原上传旧事件调用mapAsset时没有auth，isFavorite为false；V2仍发送资产本身的收藏字段。
		public, err := workerMetadataPublicAsset(upload.View, "")
		if err != nil {
			return err
		}
		if err = s.events.SendWorkerFollowUp(ctx, a.OwnerID, "on_upload_success", public); err != nil {
			return err
		}
		var exif map[string]any
		if err = json.Unmarshal(upload.View.EXIF, &exif); err != nil {
			return err
		}
		if exif == nil {
			return nil
		}
		payload, err := json.Marshal(map[string]any{"asset": workerFollowUpReadyAsset(a, upload.StackID), "exif": workerFollowUpReadyExif(exif)})
		if err != nil {
			return err
		}
		return s.events.SendWorkerFollowUp(ctx, a.OwnerID, "AssetUploadReadyV2", payload)
	case "SmartSearch":
		if outcome == domain.WorkerJobSuccess {
			return s.dispatch(ctx, []ports.QueuedJob{{Name: "AssetDetectDuplicates", Data: job.Data}})
		}
	}
	return nil
}

var _ ports.WorkerJobFollowUp = (*WorkerFollowUp)(nil)
