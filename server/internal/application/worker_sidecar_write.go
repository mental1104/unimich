package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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

var sidecarFixedZone = regexp.MustCompile(`(?i)^utc(?:([+-]\d{1,2})(?::(\d{2}))?)?$`)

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
		if *zone == "" {
			return nil
		}
		if strings.EqualFold(*zone, "GMT") {
			location = time.UTC
			fixed = true
		} else if m := sidecarFixedZone.FindStringSubmatch(*zone); m != nil {
			hours, _ := strconv.Atoi(m[1])
			minutes, _ := strconv.Atoi(m[2])
			offset := hours*60 + minutes
			if strings.HasPrefix(m[1], "-") {
				offset = hours*60 - minutes
			}
			location = time.FixedZone("", offset*60)
			fixed = true
		} else if lower := strings.ToLower(*zone); lower != "local" && lower != "system" && lower != "default" {
			var err error
			location, err = time.LoadLocation(*zone)
			if err != nil {
				return nil
			}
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
	locks, err := s.store.WorkerSidecarLocks(ctx, data.ID)
	if err != nil {
		return "", err
	}
	// 补位是图库确认记录，独立于 XMP 的写入和解锁生命周期。
	locks = slices.DeleteFunc(locks, func(property string) bool { return property == "fork.geo-fill" })
	selected := map[string]bool{}
	for _, property := range locks {
		selected[property] = true
	}
	tags := map[string]any{}
	exif := asset.Exif
	if selected["description"] {
		tags["Description"] = exif.Description
		tags["ImageDescription"] = exif.Description
	}
	if selected["dateTimeOriginal"] && exif.DateTimeOriginal != nil && *exif.DateTimeOriginal != "" {
		var zone *string
		if selected["timeZone"] {
			zone = exif.TimeZone
		}
		tags["DateTimeOriginal"] = workerSidecarDate(*exif.DateTimeOriginal, zone)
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
	if selected["dateTimeOriginal"] {
		source, err := s.store.WorkerSidecarSource(ctx, asset.ID)
		if err != nil {
			return "", err
		}
		if source != nil {
			file := source.OriginalFileName
			if file == "" {
				file = source.OriginalPath
			}
			if workerGameScreenshot(file, exif.Make, exif.Model) {
				filtered := make([]string, 0, len(locks))
				for _, property := range locks {
					if property != "dateTimeOriginal" && property != "timeZone" {
						filtered = append(filtered, property)
					}
				}
				locks = filtered
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.store.UnlockWorkerSidecarProperties(ctx, asset.ID, locks); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
