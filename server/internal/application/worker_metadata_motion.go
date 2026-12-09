package application

import (
	"context"
	"crypto/sha1"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"math"
	"strings"
	"time"
)

// WorkerMetadataMotion 保留原派生motion的范围读取、checksum重用、链接、文件创建和递归元数据/编码顺序。
type WorkerMetadataMotion struct {
	store   ports.WorkerMetadataMotionStore
	files   ports.WorkerMetadataMotionFiles
	exif    ports.WorkerMetadataRawExifReader
	paths   ports.WorkerMetadataMotionPaths
	jobs    ports.WorkerMetadataMotionJobs
	extract func(context.Context, string) error
	uuid    func() (string, error)
	clock   func() time.Time
}

// NewWorkerMetadataMotion 借用所有依赖；extract只对本次选中的motion ID递归调用原生元数据主体，不允许TS代理。
func NewWorkerMetadataMotion(store ports.WorkerMetadataMotionStore, files ports.WorkerMetadataMotionFiles, exif ports.WorkerMetadataRawExifReader, paths ports.WorkerMetadataMotionPaths, jobs ports.WorkerMetadataMotionJobs, extract func(context.Context, string) error, uuid func() (string, error), clock func() time.Time) *WorkerMetadataMotion {
	if clock == nil {
		clock = time.Now
	}
	return &WorkerMetadataMotion{store, files, exif, paths, jobs, extract, uuid, clock}
}

// ApplyWorkerMetadataMotion 在ctx下处理原独立motion分支；沿原宽catch记录失败并继续其他元数据提交，不把错误伪装成已生成视频。
func (s *WorkerMetadataMotion) ApplyWorkerMetadataMotion(ctx context.Context, asset ports.WorkerMetadataAsset, tags map[string]any, dates ports.WorkerMetadataDates, stats ports.WorkerMetadataFileStat) error {
	if e := s.apply(ctx, asset, tags, dates, stats); e != nil {
		slog.Error("Failed to extract motion video", "asset_id", asset.ID, "error", e)
	}
	return nil
}

// apply 执行实际motion步骤；上层统一保留原catch，不在中途删除已经提交的原资产或旧文件。
func (s *WorkerMetadataMotion) apply(ctx context.Context, asset ports.WorkerMetadataAsset, tags map[string]any, dates ports.WorkerMetadataDates, stats ports.WorkerMetadataFileStat) error {
	length, padding := 0.0, 0.0
	if workerPayloadTruthy(tags["MotionPhoto"]) {
		if directory, ok := tags["ContainerDirectory"].([]any); ok {
			for _, value := range directory {
				entry, _ := value.(map[string]any)
				item, _ := entry["Item"].(map[string]any)
				if item["Semantic"] == "MotionPhoto" {
					if v, ok := item["Length"].(float64); ok {
						length = v
					}
					if v, ok := item["Padding"].(float64); ok {
						padding = v
					}
					break
				}
			}
		}
	}
	if workerPayloadTruthy(tags["MicroVideo"]) {
		if offset, ok := tags["MicroVideoOffset"].(float64); ok {
			length = offset
		}
	}
	binary := workerPayloadTruthy(tags["MotionPhotoVideo"])
	embedded := tags["EmbeddedVideoType"] == "MotionPhoto_Data" && workerPayloadTruthy(tags["EmbeddedVideoFile"])
	if length == 0 && !binary && !embedded {
		return nil
	}
	var video []byte
	var e error
	if binary {
		video, e = s.exif.ExtractWorkerMetadataBinary(ctx, asset.OriginalPath, "MotionPhotoVideo")
	} else if embedded {
		video, e = s.exif.ExtractWorkerMetadataBinary(ctx, asset.OriginalPath, "EmbeddedVideoFile")
	} else {
		position := float64(stats.Size) - length - padding
		if length <= 0 || padding < 0 || position < 0 {
			return nil
		}
		if math.IsNaN(length) || math.IsInf(length, 0) || math.Trunc(length) != length || math.Trunc(position) != position || length > float64(math.MaxInt64) || position > float64(math.MaxInt64) {
			return errors.New("invalid motion photo range")
		}
		video, e = s.files.ReadWorkerMetadataMotion(ctx, asset.OriginalPath, int64(position), int64(length))
	}
	if e != nil {
		return e
	}
	checksum := sha1.Sum(video)
	motion, e := s.store.FindWorkerMetadataMotion(ctx, asset.OwnerID, asset.LibraryID, checksum[:])
	if e != nil {
		return e
	}
	isNew := false
	if motion == nil {
		uuid, e := s.uuid()
		if e != nil {
			return e
		}
		name := strings.TrimRight(asset.OriginalFileName, "/")
		name = name[strings.LastIndex(name, "/")+1:]
		if dot := strings.LastIndex(name, "."); dot > 0 && name != ".." {
			name = name[:dot]
		}
		name += ".mp4"
		created, e := s.store.CreateWorkerMetadataMotion(ctx, ports.WorkerMetadataMotionCreate{ID: uuid, OwnerID: asset.OwnerID, OriginalPath: s.paths.WorkerAndroidMotionPath(uuid, asset.OwnerID), OriginalFileName: name, LibraryID: asset.LibraryID, Checksum: checksum[:], Dates: dates, ModifiedAt: stats.ModifiedAt})
		if e == nil {
			motion = &created
			isNew = true
			if !asset.IsExternal {
				if e = s.store.AddWorkerMetadataMotionUsage(ctx, asset.OwnerID, int64(len(video)), s.clock().Truncate(time.Millisecond)); e != nil {
					return e
				}
			}
		} else if errors.Is(e, ports.ErrWorkerMetadataChecksumConflict) {
			motion, e = s.store.FindWorkerMetadataMotion(ctx, asset.OwnerID, asset.LibraryID, checksum[:])
			if e != nil {
				return e
			}
			if motion == nil {
				return nil
			}
		} else {
			return e
		}
	}
	if !isNew && motion.Visibility == "timeline" {
		if e = s.store.HideWorkerMetadataMotion(ctx, motion.ID); e != nil {
			return e
		}
	}
	if asset.LivePhotoVideoID == nil || *asset.LivePhotoVideoID != motion.ID {
		if e = s.store.LinkWorkerMetadataMotion(ctx, asset.ID, motion.ID); e != nil {
			return e
		}
		if asset.LivePhotoVideoID != nil && *asset.LivePhotoVideoID != "" {
			old, e := s.store.WorkerMetadataMotionByID(ctx, *asset.LivePhotoVideoID)
			if e != nil {
				return e
			}
			deleteOnDisk := old != nil && s.paths.WorkerIsAndroidMotionPath(old.OriginalPath)
			if e = s.jobs.QueueWorkerMotionDelete(ctx, *asset.LivePhotoVideoID, &deleteOnDisk); e != nil {
				return e
			}
		}
	}
	if !s.files.WorkerMetadataMotionExists(ctx, motion.OriginalPath) {
		if e = s.files.EnsureWorkerFolders(ctx, motion.OriginalPath); e != nil {
			return e
		}
		if e = s.files.WriteWorkerMetadataMotion(ctx, motion.OriginalPath, video); e != nil {
			return e
		}
		if s.extract == nil {
			return errors.New("worker metadata recursive extractor not wired")
		}
		if e = s.extract(ctx, motion.ID); e != nil {
			return e
		}
		if !s.jobs.WorkerMetadataMotionEncodeEnabled() {
			return nil
		}
		if e = s.store.QueueWorkerMetadataEncodeTask(ctx, motion.ID, s.clock().Truncate(time.Millisecond)); e != nil {
			return e
		}
		if e = s.jobs.QueueWorkerMetadataMotionEncode(ctx, motion.ID); e != nil {
			_ = s.store.FailWorkerMetadataEncodeTask(ctx, motion.ID, e, s.clock().Truncate(time.Millisecond))
			return e
		}
	}
	return nil
}
