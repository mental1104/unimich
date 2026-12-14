package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerSidecarWrite 保留先写文件、再登记引用、最后解锁的顺序；失败不能释放用户修改的权威值。
type WorkerSidecarWrite struct {
	store  ports.WorkerSidecarWriteStore
	writer ports.WorkerSidecarTagWriter
}

// NewWorkerSidecarWrite 借用 store/writer，不读取文件或启动 ExifTool，资源由角色拥有。
func NewWorkerSidecarWrite(store ports.WorkerSidecarWriteStore, writer ports.WorkerSidecarTagWriter) *WorkerSidecarWrite {
	return &WorkerSidecarWrite{store, writer}
}

// workerSidecarDate 将已选中的原时刻合并已选中时区；非法日期/时区返回显式 nil，与原 Luxon.toISO() 相同。
// zone 为 nil 使用进程本地时区；输入是数据库 ISO，按毫秒截断，固定零偏移使用 Z。
func workerSidecarDate(value string, zone *string) any {
	raw, _ := json.Marshal(value)
	instant, ok := workerVersionLastCheck(raw, time.Now().UTC())
	if !ok {
		return nil
	}
	location := time.Local
	fixed := false
	if zone != nil {
		if lower := strings.ToLower(*zone); lower != "local" && lower != "system" && lower != "default" {
			location = domain.CaptureTimeLocation(*zone)
			if location == nil {
				return nil
			}
			fixed = location == time.UTC
		}
	}
	instant = instant.In(location)
	_, offset := instant.Zone()
	year := fmt.Sprintf("%04d", instant.Year())
	if instant.Year() < 0 || instant.Year() > 9999 {
		year = fmt.Sprintf("%+07d", instant.Year())
	}
	text := year + instant.Format("-01-02T15:04:05.000")
	if fixed && offset == 0 {
		return text + "Z"
	}
	return text + instant.Format("-07:00")
}

func sidecarLockedDate(exif ports.WorkerSidecarExif) any {
	if exif.DateTimeOriginal == nil || !slices.Contains(exif.LockedProperties, "dateTimeOriginal") {
		return nil
	}
	var zone *string
	if slices.Contains(exif.LockedProperties, "timeZone") {
		zone = exif.TimeZone
	}
	return workerSidecarDate(*exif.DateTimeOriginal, zone)
}

// HandleWorkerJob 在 ctx 下执行原 sidecar/SidecarWrite；普通写入失败 skipped，缺少资产或 EXIF 为 failed。
// SQL/取消错误传播，写入后 SQL 失败保留实际文件和旧锁，不尝试伪造跨文件/数据库回滚。
func (s *WorkerSidecarWrite) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "sidecar" || job.Name != "SidecarWrite" {
		return "", errors.New("unsupported worker sidecar write job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	asset, err := s.store.WorkerSidecarForWrite(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if asset == nil {
		return domain.WorkerJobFailed, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// 日期、时区和补位由图库长期保留。旁车缺失或读回失败都不能恢复原片上的错误时间。
	exif := asset.Exif
	locks := slices.DeleteFunc(slices.Clone(exif.LockedProperties), func(property string) bool {
		return property == "fork.geo-fill" || property == "dateTimeOriginal" || property == "timeZone"
	})
	selected := map[string]bool{}
	for _, property := range locks {
		selected[property] = true
	}
	tags := map[string]any{}
	if selected["description"] {
		tags["Description"] = exif.Description
		tags["ImageDescription"] = exif.Description
	}
	// nil 在写入器中表示删除标签；无法确定时区时保留现有 XMP。
	if date := sidecarLockedDate(exif); date != nil {
		tags["DateTimeOriginal"] = date
	}
	if selected["latitude"] {
		tags["GPSLatitude"] = exif.Latitude
	}
	if selected["longitude"] {
		tags["GPSLongitude"] = exif.Longitude
	}
	if selected["rating"] {
		rating := 0
		if exif.Rating != nil {
			rating = *exif.Rating
		}
		tags["Rating"] = rating
	}
	if selected["tags"] {
		tags["TagsList"] = exif.Tags
	}
	if len(tags) == 0 {
		return domain.WorkerJobSkipped, nil
	}
	_, old := workerSidecarCandidates(asset.WorkerSidecarAsset)
	destination := asset.OriginalPath + ".xmp"
	if old != nil && *old != "" {
		destination = *old
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	written, err := s.writer.WriteWorkerSidecarTags(ctx, destination, tags)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !written {
		return domain.WorkerJobSkipped, nil
	}
	// 原条件检查整个（已按 sidecar 类型过滤的）数组；仅有编辑版时也不补原始引用。
	if len(asset.Files) == 0 {
		if err := s.store.SaveWorkerSidecar(ctx, data.ID, destination); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// 同一资产的写任务可能逆序完成。落盘后复核日期，至多追写一次新值，不用旧快照重放其他字段。
	for retry := 0; tags["DateTimeOriginal"] != nil; retry++ {
		current, err := s.store.WorkerSidecarForWrite(ctx, asset.ID)
		if err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if current == nil || current.OriginalPath != asset.OriginalPath {
			return domain.WorkerJobSkipped, nil
		}
		date := sidecarLockedDate(current.Exif)
		if date == tags["DateTimeOriginal"] || date == nil {
			break
		}
		if retry > 0 {
			return "", errors.New("sidecar date changed during write")
		}
		tags = map[string]any{"DateTimeOriginal": date}
		written, err = s.writer.WriteWorkerSidecarTags(ctx, destination, tags)
		if err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !written {
			return domain.WorkerJobSkipped, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(locks) > 0 {
		if err := s.store.UnlockWorkerSidecarProperties(ctx, asset.ID, locks); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}
