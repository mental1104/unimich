package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// WorkerTimelineDate 实现原独立叶子任务，不通过普通 OnJob 事件链追加元数据/缩略图或其他工作。
type WorkerTimelineDate struct {
	store      ports.WorkerTimelineStore
	files      ports.WorkerTimelineFiles
	control    ports.WorkerTimelineControl
	backupRoot string
	Intake     *WorkerMetadata
}

// NewWorkerTimelineDate 只借用依赖与原备份根；不扫描、开启队列或读取真实媒体。
func NewWorkerTimelineDate(store ports.WorkerTimelineStore, files ports.WorkerTimelineFiles, control ports.WorkerTimelineControl, backupRoot string) *WorkerTimelineDate {
	if backupRoot == "" {
		backupRoot = "/data/backups/timeline-date-freeze"
	}
	return &WorkerTimelineDate{store: store, files: files, control: control, backupRoot: backupRoot}
}

var workerTimelineFixedError = regexp.MustCompile(`^[A-Z_]+$`)
var workerTimelineChecksumPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)
var workerTimelineStagePattern = regexp.MustCompile(`(?i)\.immich-timeline-[a-f0-9-]+\.[a-z0-9]+$`)

// HandleWorkerJob 保留原开始账本在 try 外、成功/跳过在 try 内及永久错误分类；失败账本错误覆盖原执行错误。
func (s *WorkerTimelineDate) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "fork-timeline-date-freeze" {
		return "", errors.New("unsupported timeline date job")
	}
	var data struct{ ID string }
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	ref := domain.WorkerTaskRef{AssetID: data.ID, Stage: domain.TimelineDateTask}
	started, err := s.store.StartTimelineTask(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if !started {
		return domain.WorkerJobSkipped, nil
	}
	outcome, err := s.FreezeWorkerTimelineDate(ctx, data.ID)
	// 先完成原片核验。仅在没有未决发布且图库日期可用时，允许按展示日期完成。
	reason := string(outcome)
	if err != nil {
		reason = err.Error()
	}
	switch reason {
	case string(domain.TimelineExifProtected), "TIMELINE_METADATA_WARNING", "TIMELINE_INVALID_ORIGINAL_DATE":
		if done, e := s.store.FinishTimelineDisplayDate(ctx, data.ID, reason); e != nil {
			return "", e
		} else if done {
			return domain.WorkerJobSuccess, nil
		}
	}
	if err == nil {
		err = s.store.FinishWorkerTask(ctx, ref, outcome)
	}
	if err == nil {
		return outcome, nil
	}
	message := err.Error()
	if errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES) {
		message = "TIMELINE_FILE_READ_ONLY"
	} else if !workerTimelineFixedError.MatchString(message) {
		message = "TIMELINE_PROCESSING_FAILED"
	}
	permanent := message == "TIMELINE_FILE_READ_ONLY" || message == "UNSUPPORTED_TIMELINE_FORMAT" || message == "TIMELINE_PROTECTED_IDENTITY" || message == "UNSAFE_TIMELINE_FILE"
	failure := errors.New(message)
	if e := s.store.FailWorkerTask(ctx, ref, failure, !permanent && job.Attempt < job.MaxAttempts); e != nil {
		return "", e
	}
	if permanent {
		return "", &domain.UnrecoverableJobError{Message: message}
	}
	return "", failure
}

// workerTimelineRecord 编码保留原扩展字段的协议文档，失败不能被视作已保存恢复证据。
func workerTimelineRecord(record map[string]any) (json.RawMessage, error) {
	return json.Marshal(record)
}

// workerTimelineWarnings 保留原只检查 errors/warnings 数组的原片规则，不把空数组或其他字段猜成错误。
func workerTimelineWarnings(tags map[string]any) bool {
	for _, key := range []string{"errors", "warnings"} {
		if items, ok := tags[key].([]any); ok && len(items) > 0 {
			return true
		}
	}
	return false
}

// FreezeWorkerTimelineDate 完整执行 locked/prepared/embedded 协议，文件替换只发生在资产/日期/引用二次验证后的事务回调。
func (s *WorkerTimelineDate) FreezeWorkerTimelineDate(ctx context.Context, id string) (domain.WorkerJobOutcome, error) {
	asset, err := s.store.WorkerTimelineAsset(ctx, id)
	if err != nil {
		return "", err
	}
	if asset == nil || (asset.Type != "IMAGE" && asset.Type != "VIDEO") || asset.DeletedAt != nil || asset.IsOffline {
		return domain.WorkerJobSkipped, nil
	}
	// 视频按原片容器核验，数据库、旁车及照片写回流程均不能代替视频证据。
	if asset.Type == "VIDEO" {
		path := asset.OriginalPath
		cleanup := func() error { return nil }
		if asset.BackupChecksum != nil {
			if asset.BackupMetadata == nil {
				return "", errors.New("TIMELINE_PROTECTED_IDENTITY")
			}
			path, cleanup, err = s.files.RestoreWorkerMetadataOriginal(ctx, path, asset.BackupMetadata)
			if err != nil {
				return "", err
			}
		}
		present, readErr := s.files.VideoOriginalDate(ctx, id, path)
		if err := cleanup(); err != nil {
			return "", err
		}
		if readErr != nil {
			return "", readErr
		}
		if present {
			return domain.TimelineVideoPresent, nil
		}
		return domain.TimelineVideoMissing, nil
	}
	if asset.SharedDate {
		return domain.TimelineSharedDate, nil
	}
	saved, err := s.store.WorkerTimelineSaved(ctx, id)
	if err != nil {
		return "", err
	}
	var record, manual map[string]any
	if len(saved.Record) > 0 {
		if err = json.Unmarshal(saved.Record, &record); err != nil {
			return "", err
		}
	}
	if len(saved.Manual) > 0 {
		if err = json.Unmarshal(saved.Manual, &manual); err != nil {
			return "", err
		}
	}
	var date ports.WorkerTimelineDate
	var plan *ports.WorkerTimelinePlan
	if record != nil {
		version, _ := record["version"].(float64)
		phase := workerTimelineText(record["phase"])
		if version != 1 || (phase != "locked" && phase != "prepared" && phase != "embedded") {
			return "", errors.New("INVALID_TIMELINE_RECORD")
		}
		raw, _ := json.Marshal(record["date"])
		if err = json.Unmarshal(raw, &date); err != nil {
			return "", err
		}
		if _, err = workerTimelineEmbedded(map[string]any{"XMP:XMP-dc:Identifier": workerTimelineIdentifier(date)}); err != nil {
			return "", err
		}
		if record["plan"] != nil {
			raw, _ = json.Marshal(record["plan"])
			plan = &ports.WorkerTimelinePlan{}
			if err = json.Unmarshal(raw, plan); err != nil {
				return "", err
			}
			root, err := filepath.Abs(s.backupRoot)
			if err != nil {
				return "", err
			}
			if !workerTimelineChecksumPattern.MatchString(plan.BeforeChecksum) || !workerTimelineChecksumPattern.MatchString(plan.AfterChecksum) || plan.Backup != filepath.Join(root, id, plan.BeforeChecksum+filepath.Ext(asset.OriginalPath)) || filepath.Dir(plan.Stage) != filepath.Dir(asset.OriginalPath) || !workerTimelineStagePattern.MatchString(plan.Stage) {
				return "", errors.New("INVALID_TIMELINE_RECORD")
			}
		}
	}
	path := asset.OriginalPath
	cleanup := func() error { return nil }
	if asset.BackupChecksum != nil {
		if asset.BackupMetadata == nil {
			return "", errors.New("TIMELINE_PROTECTED_IDENTITY")
		}
		path, cleanup, err = s.files.RestoreWorkerMetadataOriginal(ctx, path, asset.BackupMetadata)
		if err != nil {
			return "", err
		}
	}
	if !asset.IsExternal && asset.BackupChecksum == nil {
		if files, ok := s.files.(ports.WorkerContentOriginalFiles); ok {
			path, cleanup, err = files.ResolveWorkerContentOriginal(ctx, path)
			if err != nil {
				return "", err
			}
		}
	}
	if asset.BackupChecksum != nil {
		sum, e := s.files.WorkerTimelineChecksum(ctx, path)
		if e != nil || sum != workerTimelineHex(asset.BackupChecksum) {
			return "", errors.Join(errors.New("TIMELINE_BACKUP_MISMATCH"), cleanup())
		}
	}
	if record == nil && manual == nil && asset.Initial && asset.DateTimeOriginal == nil && ValidOriginalDate(s.files.QuickOriginalDate(ctx, path)) {
		if err := cleanup(); err != nil {
			return "", err
		}
		return domain.TimelineExifPresent, nil
	}
	tags, readErr := s.files.ReadWorkerTimelineTags(ctx, path, false)
	cleanupErr := cleanup()
	if cleanupErr != nil {
		return "", cleanupErr
	}
	if readErr != nil {
		return "", readErr
	}
	hasOriginal := ValidOriginalDate(workerTimelineText(tags["EXIF:ExifIFD:DateTimeOriginal"]))
	// 不可写格式无需解析全部写入证据。仅由账本在同一条 SQL 内确认照片记录的展示日期。
	if timelineDatabaseFallback(tags, workerTimelineText(record["phase"])) {
		return domain.TimelineExifUnsupported, nil
	}
	// 已存在的真实拍摄日期不重写。prepared/embedded 必须继续走恢复和签名验证。
	if (record == nil || record["phase"] == "locked") && hasOriginal && (manual == nil || asset.DateTimeOriginal != nil) {
		notes, _ := tags["dateNotices"].([]string)
		for _, note := range notes {
			if (strings.HasPrefix(note, "[minor] Possibly incorrect maker notes offsets") || strings.HasPrefix(note, "[minor] Bad MakerNotes directory") || strings.HasPrefix(note, "[minor] Bad format (")) && !timelineNoticeMatches(*asset, tags) {
				return "", errors.New("TIMELINE_METADATA_WARNING")
			}
		}
		if workerTimelineWarnings(tags) && len(notes) == 0 {
			return "", errors.New("TIMELINE_METADATA_WARNING")
		}
		if asset.DateTimeOriginal != nil && asset.TimeZone != nil {
			if taken, ok := workerTimelineParse(workerTimelineText(tags["EXIF:ExifIFD:DateTimeOriginal"]), *asset.TimeZone); ok && !taken.Truncate(time.Second).Equal(asset.DateTimeOriginal.Truncate(time.Second)) {
				notes = append(notes, "TIMELINE_DATABASE_DATE_DIFFERS")
			}
		}
		if len(notes) > 0 {
			if err := s.store.SaveTimelineNotice(ctx, id, notes); err != nil {
				return "", err
			}
		}
		return domain.TimelineExifPresent, nil
	}
	if workerTimelineWarnings(tags) {
		return "", errors.New("TIMELINE_METADATA_WARNING")
	}
	embedded, err := workerTimelineEmbedded(tags)
	if err != nil {
		return "", err
	}
	if record != nil && record["phase"] == "embedded" {
		checksum, err := s.files.WorkerTimelineChecksum(ctx, asset.OriginalPath)
		if err != nil {
			return "", err
		}
		expected := workerTimelineText(record["embeddedChecksum"])
		if plan != nil {
			expected = plan.AfterChecksum
		}
		if hasOriginal && embedded != nil && workerTimelineSame(embedded, date) && expected == checksum {
			if plan == nil {
				return domain.TimelineExifPresent, nil
			}
			return domain.WorkerJobSuccess, nil
		}
		if plan != nil || embedded == nil || !workerTimelineSame(embedded, date) || expected != checksum {
			return "", errors.New("TIMELINE_EMBEDDED_FILE_CHANGED")
		}
		record["phase"] = "locked"
	}
	// 其他时间证据仅用于保留已提取的时间线，不能代替 EXIF。无法安全写入时不新建 locked 记录。
	if !hasOriginal && (record == nil || record["phase"] == "locked") {
		if asset.BackupChecksum != nil || asset.BackupSourceID != nil || !asset.IsExternal || asset.ChecksumAlgorithm != "sha1-path" {
			return domain.TimelineExifProtected, nil
		}
		if _, present := tags["EXIF:ExifIFD:DateTimeOriginal"]; present {
			return "", errors.New("TIMELINE_INVALID_ORIGINAL_DATE")
		}
	}
	if record != nil && record["phase"] == "locked" && manual == nil && !workerTimelineCompatibleOriginal(tags, date) {
		return domain.TimelineExifProtected, nil
	}
	preserveDate := workerTimelineHasDate(tags)
	if record == nil && manual == nil && embedded == nil && !preserveDate {
		sidecar, err := s.store.WorkerTimelineSidecar(ctx, id)
		if err != nil {
			return "", err
		}
		if sidecar != nil {
			sidecarTags, err := s.files.ReadWorkerTimelineTags(ctx, *sidecar, true)
			if err != nil {
				return "", err
			}
			if sidecarTags != nil && workerTimelineHasDate(sidecarTags) {
				preserveDate = true
			}
		}
	}
	if record == nil {
		control, err := s.control.Control(ctx)
		if err != nil {
			return "", err
		}
		historical := control.ActivatedAt == nil
		if control.ActivatedAt != nil {
			at, ok := workerTimelineParse(*control.ActivatedAt, "UTC")
			historical = !ok || asset.CreatedAt.Before(at)
		}
		evidence := *asset
		if asset.Initial && s.Intake != nil && manual == nil && embedded == nil {
			if err = s.Intake.intakeDate(ctx, &evidence); err != nil {
				return "", err
			}
		}
		date, err = workerTimelineChoose(evidence, historical || preserveDate, manual, embedded)
		if err != nil {
			return "", err
		}
		if manual == nil && !workerTimelineCompatibleOriginal(tags, date) {
			return domain.TimelineExifProtected, nil
		}
		checksum := any(nil)
		if asset.ContentChecksum != nil {
			checksum = workerTimelineHex(asset.ContentChecksum)
		}
		record = map[string]any{"version": 1, "phase": "locked", "date": date, "previous": map[string]any{"fileCreatedAt": workerTimelineJSDate(&asset.FileCreatedAt), "localDateTime": workerTimelineJSDate(&asset.LocalDateTime), "dateTimeOriginal": workerTimelineJSDate(asset.DateTimeOriginal), "timeZone": asset.TimeZone, "lockedProperties": asset.LockedProperties, "contentChecksum": checksum}}
		raw, err := workerTimelineRecord(record)
		if err != nil {
			return "", err
		}
		if err = s.store.LockWorkerTimelineDate(ctx, *asset, date, raw); err != nil {
			return "", err
		}
	}
	if hasOriginal && asset.BackupChecksum == nil && asset.BackupSourceID == nil && embedded != nil && record["phase"] == "locked" && workerTimelineSame(embedded, date) {
		checksum, err := s.files.WorkerTimelineChecksum(ctx, asset.OriginalPath)
		if err != nil {
			return "", err
		}
		record["phase"] = "embedded"
		record["embeddedChecksum"] = checksum
		record["adopted"] = true
		raw, err := workerTimelineRecord(record)
		if err != nil {
			return "", err
		}
		if err = s.store.SaveWorkerTimelineRecord(ctx, id, raw); err != nil {
			return "", err
		}
		return domain.TimelineExifPresent, nil
	}
	if record["phase"] == "locked" && manual == nil && asset.MobileCreated != nil {
		instant, ok := workerTimelineParse(workerTimelineText(date["instant"]), "UTC")
		if !ok || !asset.MobileCreated.Truncate(time.Second).Equal(instant.Truncate(time.Second)) {
			return domain.TimelineExifProtected, nil
		}
	}
	shared, protected, err := s.store.WorkerTimelineGroup(ctx, *asset, date)
	if err != nil {
		return "", err
	}
	if !asset.IsExternal || asset.ChecksumAlgorithm != "sha1-path" || asset.BackupChecksum != nil || asset.BackupSourceID != nil || protected {
		return domain.TimelineExifProtected, nil
	}
	// 一些 JPEG 把拍摄时间写在 IFD0。只读确认一致的组，不为移动标签而重写原片。
	if record["phase"] == "locked" && manual == nil && tags["EXIF:IFD0:DateTimeOriginal"] != nil {
		if !workerTimelineSharedExisting(tags, date) || (len(shared) == 0 && !timelineStandaloneIFD(*asset, tags, date)) {
			return domain.TimelineExifProtected, nil
		}
		if len(shared) == 0 {
			return domain.TimelineExifPresent, nil
		}
		err = s.store.ConfirmWorkerTimelineGroup(ctx, *asset, date, shared, func() (string, error) {
			return s.files.WorkerTimelineChecksum(ctx, asset.OriginalPath)
		})
		return domain.TimelineExifPresent, err
	}
	if record["phase"] == "prepared" && plan != nil {
		checksum, err := s.files.WorkerTimelineChecksum(ctx, asset.OriginalPath)
		if err != nil {
			return "", err
		}
		if checksum == plan.AfterChecksum {
			backup, err := s.files.WorkerTimelineChecksum(ctx, plan.Backup)
			if err != nil {
				return "", err
			}
			if backup != plan.BeforeChecksum {
				return "", errors.New("TIMELINE_BACKUP_MISMATCH")
			}
			signature, err := s.files.WorkerTimelineSignature(ctx, asset.OriginalPath)
			if err != nil {
				return "", err
			}
			record["phase"] = "embedded"
			raw, err := workerTimelineRecord(record)
			if err != nil {
				return "", err
			}
			return domain.WorkerJobSuccess, s.store.PublishWorkerTimelineDate(ctx, *asset, date, *plan, saved.Manual, raw, nil, func() (string, error) {
				current, err := s.files.WorkerTimelineSignature(ctx, asset.OriginalPath)
				if err != nil || current != signature {
					return "", errors.New("TIMELINE_FILE_CHANGED")
				}
				return current, nil
			})
		}
	}
	prepared, err := s.files.PrepareWorkerTimelineFile(ctx, asset.OriginalPath, id, date, s.backupRoot)
	if err != nil {
		return "", err
	}
	prepared.Shared = shared
	record["phase"] = "prepared"
	record["plan"] = prepared
	raw, err := workerTimelineRecord(record)
	if err != nil {
		return "", err
	}
	if err = s.store.SaveWorkerTimelineRecord(ctx, id, raw); err != nil {
		return "", err
	}
	record["phase"] = "embedded"
	finished, err := workerTimelineRecord(record)
	if err != nil {
		return "", err
	}
	publishErr := s.store.PublishWorkerTimelineDate(ctx, *asset, date, prepared, saved.Manual, finished, func() error { return s.files.PublishWorkerTimelineFile(ctx, prepared.Stage, asset.OriginalPath) }, func() (string, error) { return s.files.WorkerTimelineSignature(ctx, asset.OriginalPath) })
	removeErr := s.files.RemoveWorkerTimelineStage(ctx, prepared.Stage)
	if removeErr != nil {
		return "", removeErr
	}
	return domain.WorkerJobSuccess, publishErr
}

// workerTimelineHex 仅编码原 contentChecksum 的恢复证据，不更换上传 checksum。
func workerTimelineHex(value []byte) string {
	const alphabet = "0123456789abcdef"
	var out strings.Builder
	for _, b := range value {
		out.WriteByte(alphabet[b>>4])
		out.WriteByte(alphabet[b&15])
	}
	return out.String()
}

// workerTimelineJSDate 保留原 Date.toJSON 的毫秒及 UTC 字符串，NULL 不变。
func workerTimelineJSDate(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format("2006-01-02T15:04:05.000Z")
}

// ValidateTimelineSnapshot 约束共享源的恢复快照身份，沿用手机备份目录规则。
func ValidateTimelineSnapshot(path, root, id string, sum []byte) error {
	return referenceAssertSnapshotIdentity(path, root, id, sum)
}

func workerTimelineSharedExisting(tags map[string]any, date ports.WorkerTimelineDate) bool {
	return tags["File:FileType"] == "JPEG" && !workerTimelineWarnings(tags) && ValidOriginalDate(workerTimelineText(tags["EXIF:IFD0:DateTimeOriginal"])) && workerTimelineCompatibleOriginal(tags, date)
}

func timelineNoticeMatches(a ports.WorkerTimelineAsset, tags map[string]any) bool {
	if a.MobileCreated == nil || a.DateTimeOriginal == nil || !a.MobileCreated.Equal(*a.DateTimeOriginal) {
		return false
	}
	text := workerTimelineText(tags["EXIF:ExifIFD:DateTimeOriginal"])
	if text != a.LocalDateTime.UTC().Format("2006:01:02 15:04:05") {
		return false
	}
	if a.TimeZone != nil && *a.TimeZone != "" {
		taken, ok := workerTimelineParse(text, *a.TimeZone)
		return ok && taken.Equal(*a.DateTimeOriginal)
	}
	return true
}

func timelineDatabaseFallback(tags map[string]any, phase string) bool {
	if phase != "" && phase != "locked" {
		return false
	}
	kind := workerTimelineText(tags["File:FileType"])
	return kind != "" && kind != "JPEG" && kind != "PNG" && (!ValidOriginalDate(workerTimelineText(tags["EXIF:ExifIFD:DateTimeOriginal"])) || workerTimelineWarnings(tags))
}

// 非标准 IFD0 只读确认。锁定瞬间、照片详情和时间线必须一致，手机证据存在时也要吻合。
func timelineStandaloneIFD(a ports.WorkerTimelineAsset, tags map[string]any, date ports.WorkerTimelineDate) bool {
	if a.DateTimeOriginal == nil || !a.FileCreatedAt.Equal(*a.DateTimeOriginal) || a.MobileCreated != nil && !a.MobileCreated.Equal(*a.DateTimeOriginal) {
		return false
	}
	instant, ok := workerTimelineParse(workerTimelineText(date["instant"]), "UTC")
	return ok && instant.Equal(*a.DateTimeOriginal) && workerTimelineText(tags["EXIF:IFD0:DateTimeOriginal"]) == a.LocalDateTime.UTC().Format("2006:01:02 15:04:05")
}
