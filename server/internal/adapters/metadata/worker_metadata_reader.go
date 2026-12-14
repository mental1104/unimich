package metadata

import (
	"context"
	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/mental1104/immich/server/internal/whitebalance"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// WorkerMetadataReader 合并原ExifTool/ffprobe/侧车读取；依赖均借用，不持有数据库或后台进程池。
type WorkerMetadataReader struct {
	exif  ports.WorkerMetadataRawExifReader
	probe ports.WorkerMetadataMediaProbe
	geo   *WorkerMetadataGeoTZ
}

// NewWorkerMetadataReader 绑定exif/probe及精确geo数据；实例不访问原片或启动扫描。
func NewWorkerMetadataReader(exif ports.WorkerMetadataRawExifReader, probe ports.WorkerMetadataMediaProbe, geo *WorkerMetadataGeoTZ) *WorkerMetadataReader {
	return &WorkerMetadataReader{exif, probe, geo}
}

// workerMetadataVideoExtension 复现原mimeTypes.isVideo扩展名表；判断参数覆盖而非猜测内容编码。
func workerMetadataVideoExtension(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".3gp", ".3gpp", ".avi", ".flv", ".insv", ".m2t", ".m2ts", ".m4v", ".mkv", ".mov", ".mp4", ".mpe", ".mpeg", ".mpg", ".mts", ".mxf", ".ts", ".vob", ".webm", ".wmv":
		return true
	}
	return false
}

// readTags 在ctx下只读一次原片；沿原MetadataRepository.catch将ExifTool读取失败降为空标签，取消则传播。
func (s *WorkerMetadataReader) readTags(ctx context.Context, file string) (ports.WorkerMetadataParsedTags, error) {
	empty := ports.WorkerMetadataParsedTags{Tags: map[string]any{}, Dates: map[string]ports.WorkerMetadataDate{}, Errors: []string{}, Warnings: []string{}}
	raw, e := s.exif.ReadWorkerMetadataRaw(ctx, file, workerMetadataVideoExtension(file))
	if e != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, nil
	}
	return NormalizeWorkerMetadataTags(raw, s.geo)
}

// ARW 的 ImageSize 可能包含传感器边缘。只有原片的有效裁幅与拍摄尺寸
// 一致且未超出原始画幅时，才使用该尺寸来对齐内嵌 JPEG 和相机对焦框。
func sonyARWSize(tags map[string]any) string {
	if tags["FileType"] != "ARW" || !strings.EqualFold(workerMetadataTagString(tags["Make"]), "Sony") {
		return ""
	}
	crop := strings.Fields(workerMetadataTagString(tags["DefaultCropSize"]))
	if len(crop) != 2 {
		return ""
	}
	for i, dim := range []string{"ImageWidth", "ImageHeight"} {
		size, err := strconv.ParseUint(crop[i], 10, 32)
		raw, rawErr := strconv.ParseUint(workerMetadataTagString(tags[dim]), 10, 32)
		if err != nil || rawErr != nil || size == 0 || size > raw || crop[i] != workerMetadataTagString(tags["Exif"+dim]) {
			return ""
		}
	}
	return strings.Join(crop, "x")
}

// ReadWorkerMetadata 在ctx下先启动原片、首个未编辑侧车和可选probe，再沿原日期/时区/时长/HEIF规则合并；probe错误传播。
func (s *WorkerMetadataReader) ReadWorkerMetadata(ctx context.Context, asset ports.WorkerMetadataReadAsset) (ports.WorkerMetadataReadResult, error) {
	var out ports.WorkerMetadataReadResult
	var media, sidecar ports.WorkerMetadataParsedTags
	var mediaError, sidecarError, probeError error
	var pending sync.WaitGroup
	pending.Add(1)
	go func() { defer pending.Done(); media, mediaError = s.readTags(ctx, asset.OriginalPath) }()
	sidecarPath := ""
	for _, file := range asset.Files {
		if file.Type == "sidecar" && !file.IsEdited {
			sidecarPath = file.Path
			break
		}
	}
	if sidecarPath != "" {
		pending.Add(1)
		go func() { defer pending.Done(); sidecar, sidecarError = s.readTags(ctx, sidecarPath) }()
	}
	ext := strings.ToLower(filepath.Ext(asset.OriginalPath))
	shouldProbe := asset.Type == "VIDEO" || ext == ".gif"
	videoTags := map[string]any{}
	if shouldProbe {
		pending.Add(1)
		go func() {
			defer pending.Done()
			info, e := s.probe.ProbeWorkerMetadata(ctx, asset.OriginalPath, false)
			if e != nil {
				probeError = e
				return
			}
			out.Format = &info.Format
			if len(info.AudioStreams) > 0 {
				out.Audio = &info.AudioStreams[0]
			}
			if len(info.VideoStreams) > 0 {
				out.Video = &info.VideoStreams[0]
				video := out.Video
				if video.TimeBase != nil && *video.TimeBase != 0 {
					out.Packets, probeError = s.probe.ProbeWorkerMetadataPackets(ctx, asset.OriginalPath, video.Index, video.TimeBase, video.Duration)
					if probeError != nil {
						return
					}
				}
				if video.Width != 0 {
					videoTags["ImageWidth"] = video.Width
				}
				if video.Height != 0 {
					videoTags["ImageHeight"] = video.Height
				}
				switch video.Rotation {
				case -90:
					videoTags["Orientation"] = float64(6)
				case 0:
					videoTags["Orientation"] = float64(1)
				case 90:
					videoTags["Orientation"] = float64(8)
				case 180:
					videoTags["Orientation"] = float64(3)
				}
			}
			if info.Format.Duration != 0 {
				videoTags["Duration"] = info.Format.Duration
			}
		}()
	}
	pending.Wait()
	if mediaError != nil {
		return out, mediaError
	}
	if sidecarError != nil {
		return out, sidecarError
	}
	if probeError != nil {
		return out, probeError
	}
	dateKeys := []string{"SubSecDateTimeOriginal", "SubSecCreateDate", "DateTimeOriginal", "CreationDate", "CreateDate", "MediaCreateDate", "DateTimeCreated", "GPSDateTime", "DateTimeUTC", "SonyDateTime2", "SourceImageCreateTime"}
	// 只取本次原片读取值，防止旁车调色参数覆盖拍摄设置。失败降级时不清除旧值。
	if asset.Type == "IMAGE" && len(media.Errors) == 0 && media.Tags["FileType"] != nil {
		if size := sonyARWSize(media.Tags); size != "" {
			media.Tags["ImageSize"] = size
		}
		out.WhiteBalance = whitebalance.Parse(media.Tags)
		out.WhiteBalanceRead = true
		// 旁路只接收原片白名单字段。生成失败时仍排队，从对应原片重新读取。
		out.CaptureSnapshot, _ = capture.Snapshot(media.Tags)
	}
	sidecarHasDate := false
	for _, key := range dateKeys {
		if _, exists := sidecar.Dates[key]; exists {
			sidecarHasDate = true
			break
		}
	}
	if sidecarHasDate {
		for _, key := range dateKeys {
			delete(media.Tags, key)
			delete(media.Dates, key)
		}
		for _, key := range []string{"zone", "tz", "zoneSource"} {
			delete(media.Tags, key)
		}
		media.Zone, media.ZoneSource = "", ""
		media.ZoneLocation = nil
	}
	animated := false
	switch ext {
	case ".avif", ".gif", ".heic", ".heif", ".jxl", ".png", ".webp":
		animated = true
	}
	if shouldProbe || !animated {
		delete(media.Tags, "Duration")
	}
	delete(sidecar.Tags, "Duration")
	switch ext {
	case ".avif", ".heic", ".heif", ".hif":
		rotation, ok := media.Tags["Rotation"].(float64)
		orientation := float64(0)
		if ok {
			switch rotation {
			case 0:
				orientation = 1
			case 1:
				orientation = 8
			case 2:
				orientation = 3
			case 3:
				orientation = 6
			}
		}
		if orientation == 0 {
			delete(media.Tags, "Orientation")
		} else {
			media.Tags["Orientation"] = orientation
		}
	}
	for key, value := range videoTags {
		media.Tags[key] = value
	}
	if _, present := sidecar.Tags["errors"]; present {
		media.Errors = sidecar.Errors
	}
	if _, present := sidecar.Tags["warnings"]; present {
		media.Warnings = sidecar.Warnings
	}
	for key, value := range sidecar.Tags {
		media.Tags[key] = value
	}
	for key, value := range sidecar.Dates {
		media.Dates[key] = value
	}
	if sidecar.Zone != "" {
		media.Zone, media.ZoneSource = sidecar.Zone, sidecar.ZoneSource
		media.ZoneLocation = sidecar.ZoneLocation
	}
	out.Parsed = media
	return out, nil
}
