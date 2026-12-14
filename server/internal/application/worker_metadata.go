package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
	"sync"
	"time"
)

// WorkerMetadataDependencies 显式注入单资产完整业务依赖；nil重分支不能默默当成功，从而避免未接线时丢失功能。
type WorkerMetadataDependencies struct {
	Store          ports.WorkerMetadataWriteStore
	Config         ports.WorkerMetadataConfig
	Reader         ports.WorkerMetadataReader
	Files          ports.WorkerMetadataFiles
	Tags           ports.TagStore
	Geocoder       ports.WorkerMetadataGeocoder
	Jobs           ports.WorkerMetadataQueueJobs
	Faces          ports.WorkerMetadataFaceImporter
	Motion         ports.WorkerMetadataMotionImporter
	Live           ports.WorkerMetadataLiveLinker
	Events         ports.WorkerMetadataExtractedEvents
	Clock          func() time.Time
	BackupLocation *time.Location
	BackupRoot     string
}

// WorkerMetadata 承担原AssetExtractMetadata主体，重分支必须绑定真实适配；尚未注册运行角色。
type WorkerMetadata struct{ deps WorkerMetadataDependencies }

// NewWorkerMetadata 只组装deps，默认真实clock，不启动工具进程、队列或任何扫描。
func NewWorkerMetadata(deps WorkerMetadataDependencies) *WorkerMetadata {
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	return &WorkerMetadata{deps}
}

// WorkerMetadataPolicy 在ctx下读取原共享缓存配置，不另外存储默认值。
func (s *ServerInfo) WorkerMetadataPolicy(ctx context.Context, cached bool) (ports.WorkerMetadataPolicy, error) {
	value, e := s.WorkerConfiguration(ctx, cached)
	if e != nil {
		return ports.WorkerMetadataPolicy{}, e
	}
	faces, a := configValue(value, "metadata", "faces", "import").(bool)
	reverse, b := configValue(value, "reverseGeocoding", "enabled").(bool)
	if !a || !b {
		return ports.WorkerMetadataPolicy{}, errors.New("invalid worker metadata configuration")
	}
	return ports.WorkerMetadataPolicy{FacesImport: faces, ReverseGeocoding: reverse}, nil
}

// HandleWorkerJob 在ctx下保持配置/资产并读、引用恢复与finally清理；缺失资产返回原空结果，恢复路径不写回资产。
func (s *WorkerMetadata) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (outcome domain.WorkerJobOutcome, err error) {
	if job.Queue != "metadataExtraction" || job.Name != "AssetExtractMetadata" {
		return "", errors.New("unsupported worker metadata extraction job")
	}
	if e := ctx.Err(); e != nil {
		return "", e
	}
	var data map[string]any
	if e := json.Unmarshal(job.Data, &data); e != nil {
		return "", e
	}
	id, _ := data["id"].(string)
	var asset *ports.WorkerMetadataAsset
	var policy ports.WorkerMetadataPolicy
	var assetError, configError error
	var pending sync.WaitGroup
	pending.Add(2)
	go func() { defer pending.Done(); asset, assetError = s.deps.Store.WorkerMetadataAsset(ctx, id) }()
	go func() { defer pending.Done(); policy, configError = s.deps.Config.WorkerMetadataPolicy(ctx, true) }()
	pending.Wait()
	if configError != nil {
		return "", configError
	}
	if assetError != nil {
		return "", assetError
	}
	if asset == nil {
		return "", nil
	}
	if asset.BackupChecksum != nil {
		path, recipe, e := s.deps.Store.WorkerMetadataOriginal(ctx, asset.ID)
		if e != nil {
			return "", e
		}
		if recipe == nil {
			return "", errors.New("Missing backup metadata recovery")
		}
		temporary, cleanup, e := s.deps.Files.RestoreWorkerMetadataOriginal(ctx, path, recipe)
		if e != nil {
			return "", e
		}
		defer func() {
			if e := cleanup(); e != nil {
				err = e
			}
		}()
		copy := *asset
		copy.OriginalPath = temporary
		asset = &copy
	} else if originals, ok := s.deps.Files.(ports.WorkerContentOriginalFiles); ok {
		resolved, cleanup, cause := originals.ResolveWorkerContentOriginal(ctx, asset.OriginalPath)
		if cause != nil {
			return "", cause
		}
		defer func() { err = errors.Join(err, cleanup()) }()
		copy := *asset
		copy.ContentVersion = resolved != asset.OriginalPath
		copy.OriginalPath = resolved
		asset = &copy
	}
	return s.extract(ctx, *asset, policy, data)
}

// redirect 在ctx下先按force=true写原账本，再投递保留原data其他字段的已分类VIDEO任务；投递失败尽力记失败。
func (s *WorkerMetadata) redirect(ctx context.Context, asset ports.WorkerMetadataAsset, data map[string]any) error {
	data["assetType"], data["force"] = "VIDEO", true
	ids, e := s.deps.Store.QueueWorkerMetadataTasks(ctx, []string{asset.ID}, true, s.deps.Clock().Truncate(time.Millisecond))
	if e != nil {
		return e
	}
	if len(ids) == 0 {
		return nil
	}
	encoded, e := json.Marshal(data)
	if e != nil {
		return e
	}
	if e = s.deps.Jobs.QueueWorkerMetadataExtraction(ctx, asset.ID, encoded, "VIDEO"); e != nil {
		_ = s.deps.Store.FailWorkerMetadataTask(ctx, asset.ID, e)
	}
	return e
}

// extract 在ctx下执行原单资产全流程，独立提交失败不回滚其他已成功的资产/EXIF/motion/人脸更新。
func (s *WorkerMetadata) extract(ctx context.Context, asset ports.WorkerMetadataAsset, policy ports.WorkerMetadataPolicy, data map[string]any) (domain.WorkerJobOutcome, error) {
	if strings.HasSuffix(strings.ToLower(asset.OriginalPath), ".insv") {
		if e := s.deps.Store.SkipWorkerMetadataTask(ctx, asset.ID, s.deps.Clock().Truncate(time.Millisecond)); e != nil {
			return "", e
		}
		return domain.WorkerJobSkipped, nil
	}
	if asset.Type == "VIDEO" && data["assetType"] != "VIDEO" {
		if e := s.redirect(ctx, asset, data); e != nil {
			return "", e
		}
		return domain.WorkerJobSkipped, nil
	}
	var result ports.WorkerMetadataReadResult
	var stats ports.WorkerMetadataFileStat
	var readError, statError error
	var pending sync.WaitGroup
	pending.Add(2)
	go func() {
		defer pending.Done()
		result, readError = s.deps.Reader.ReadWorkerMetadata(ctx, ports.WorkerMetadataReadAsset{OriginalPath: asset.OriginalPath, Type: asset.Type, Files: asset.Files})
	}()
	go func() {
		defer pending.Done()
		stats, statError = s.deps.Files.StatWorkerMetadataFile(ctx, asset.OriginalPath)
	}()
	pending.Wait()
	if readError != nil {
		return "", readError
	}
	if statError != nil {
		return "", statError
	}
	if asset.BackupChecksum != nil || asset.ContentVersion {
		stats.ModifiedAt, stats.BirthTime = asset.FileModifiedAt, asset.FileCreatedAt
	}
	stats.ModifiedAt = workerMetadataMilliseconds(stats.ModifiedAt)
	dates := workerMetadataChooseDates(asset, result.Parsed, stats, s.deps.Clock(), s.deps.BackupLocation, s.deps.BackupRoot)
	saved, e := s.deps.Store.WorkerMetadataSavedDate(ctx, asset.ID)
	if e != nil {
		return "", e
	}
	if saved != nil && saved.GeoFill && saved.DateTimeOriginal != nil {
		// 尤其无时区的相机照片，保留原有当地时间，不按补上的坐标重新解释。
		dates = ports.WorkerMetadataDates{DateTimeOriginal: asset.FileCreatedAt, LocalDateTime: asset.LocalDateTime, TimeZone: saved.TimeZone}
	} else if saved != nil && saved.DateTimeOriginal != nil {
		zone := "UTC"
		if saved.TimeZone != nil {
			zone = *saved.TimeZone
		}
		if loc := workerMetadataSavedZone(zone); loc != nil {
			instant := saved.DateTimeOriginal.Truncate(time.Millisecond).In(loc)
			dates = ports.WorkerMetadataDates{DateTimeOriginal: instant, LocalDateTime: workerMetadataWallUTC(instant), TimeZone: saved.TimeZone}
		}
	}
	exif, update, e := s.prepare(ctx, asset, result, stats, dates, policy)
	if e != nil {
		return "", e
	}
	// 原数据库可能保留微秒，补位时不使用毫秒快照重写拍摄列。
	update.KeepCapture = saved != nil && saved.GeoFill
	if result.WhiteBalanceRead && asset.Type == "IMAGE" && asset.WhiteBalanceSource != "" {
		exif["whiteBalance"] = result.WhiteBalance
		exif["wbSource"] = asset.WhiteBalanceSource
	}
	encoded, e := json.Marshal(exif)
	if e != nil {
		return "", e
	}
	audio, video, keyframes, e := workerMetadataStreams(asset.ID, result)
	if e != nil {
		return "", e
	}
	tags := result.Parsed.Tags
	actions := []func() error{func() error { return s.deps.Store.SaveWorkerMetadataAsset(ctx, update) }, func() error {
		if e := s.deps.Store.SaveWorkerMetadataExif(ctx, encoded, audio, video, keyframes); e != nil {
			return e
		}
		return s.applyTagList(ctx, asset)
	}}
	if asset.Type == "IMAGE" && (workerPayloadTruthy(tags["MotionPhoto"]) || workerPayloadTruthy(tags["MicroVideo"])) {
		if s.deps.Motion == nil {
			return "", errors.New("worker metadata motion branch not wired")
		}
		actions = append(actions, func() error { return s.deps.Motion.ApplyWorkerMetadataMotion(ctx, asset, tags, dates, stats) })
	}
	if policy.FacesImport && workerMetadataHasFaces(tags) {
		if s.deps.Faces == nil {
			return "", errors.New("worker metadata face branch not wired")
		}
		actions = append(actions, func() error {
			var faces []ports.WorkerMetadataExistingFace
			if e := json.Unmarshal(asset.Faces, &faces); e != nil {
				return e
			}
			raw, e := json.Marshal(map[string]any{"RegionInfo": tags["RegionInfo"], "Orientation": tags["Orientation"]})
			if e != nil {
				return e
			}
			return s.deps.Faces.Apply(ctx, ports.WorkerMetadataFaceAsset{ID: asset.ID, OwnerID: asset.OwnerID, ClusterGroupID: asset.ClusterGroupID, Faces: faces}, raw)
		})
	}
	var first error
	var mu sync.Mutex
	pending.Add(len(actions))
	for _, action := range actions {
		go func() {
			defer pending.Done()
			if e := action(); e != nil {
				mu.Lock()
				if first == nil {
					first = e
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	if first != nil {
		return "", first
	}
	if cid := exif["livePhotoCID"]; workerPayloadTruthy(cid) {
		if s.deps.Live == nil {
			return "", errors.New("worker metadata live photo branch not wired")
		}
		if e := s.deps.Live.LinkWorkerMetadataLive(ctx, asset, versionISOText(cid)); e != nil {
			return "", e
		}
	}
	if e := s.deps.Store.SaveWorkerMetadataLegacyCompletion(ctx, asset.ID, s.deps.Clock().Truncate(time.Millisecond)); e != nil {
		return "", e
	}
	revision := ""
	if asset.Type == "IMAGE" {
		revision = asset.CaptureRevision
	}
	if e := s.deps.Store.CompleteWorkerMetadataTask(ctx, asset.ID, s.deps.Clock().Truncate(time.Millisecond), revision, result.CaptureSnapshot); e != nil {
		return "", e
	}
	if s.deps.Events == nil {
		return "", errors.New("worker metadata extracted listeners not wired")
	}
	var source json.RawMessage
	if value, present := data["source"]; present {
		source, e = json.Marshal(value)
		if e != nil {
			return "", e
		}
	}
	asset.NoMediaStreams = asset.Type == "VIDEO" && result.Format != nil && result.Format.NoMediaStreams
	return "", s.deps.Events.WorkerMetadataExtracted(ctx, asset, source)
}

// applyTagList 在ctx下重读真实EXIF标签（包括属性锁），沿原逐路径upsert和末尾替换关联，不清理未引用标签。
func (s *WorkerMetadata) applyTagList(ctx context.Context, asset ports.WorkerMetadataAsset) error {
	tags, e := s.deps.Store.WorkerMetadataTagList(ctx, asset.ID)
	if e != nil {
		return e
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, tag := range tags {
		if seen[tag] {
			continue
		}
		seen[tag] = true
		var parent *string
		value := ""
		for _, part := range strings.Split(tag, "/") {
			if part == "" {
				continue
			}
			if value != "" {
				value += "/"
			}
			value += part
			row, e := s.deps.Tags.UpsertTag(ctx, asset.OwnerID, value, parent)
			if e != nil {
				return e
			}
			id := row.ID
			parent = &id
		}
		if parent != nil {
			ids = append(ids, *parent)
		}
	}
	return s.deps.Store.ReplaceWorkerMetadataTags(ctx, asset.ID, ids)
}

// intakeDate 仅为首次待写图片提供时间、时区和相机证据。不提交元数据或触发下游任务。
func (s *WorkerMetadata) intakeDate(ctx context.Context, a *ports.WorkerTimelineAsset) error {
	asset, err := s.deps.Store.WorkerMetadataAsset(ctx, a.ID)
	if err != nil {
		return err
	}
	if asset == nil || asset.OriginalPath != a.OriginalPath || asset.BackupChecksum != nil {
		return errors.New("TIMELINE_DATE_CHANGED")
	}
	read, err := s.deps.Reader.ReadWorkerMetadata(ctx, ports.WorkerMetadataReadAsset{OriginalPath: asset.OriginalPath, Type: asset.Type, Files: asset.Files})
	if err != nil {
		return err
	}
	stats, err := s.deps.Files.StatWorkerMetadataFile(ctx, asset.OriginalPath)
	if err != nil {
		return err
	}
	dates := workerMetadataChooseDates(*asset, read.Parsed, stats, s.deps.Clock(), s.deps.BackupLocation, s.deps.BackupRoot)
	if v, ok := read.Parsed.Tags["Make"].(string); ok {
		a.Make = &v
	}
	if v, ok := read.Parsed.Tags["Model"].(string); ok {
		a.Model = &v
	}
	if a.DateTimeOriginal == nil {
		a.LocalDateTime = dates.LocalDateTime
		a.TimeZone = dates.TimeZone
	}
	return nil
}
