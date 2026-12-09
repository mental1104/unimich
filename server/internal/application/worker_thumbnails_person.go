package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"path/filepath"
	"strings"
)

// WorkerPersonThumbnail 迁移原人物缩略图主体，借用真实渲染器/路径和文件夹能力，不修改人脸框或原片。
type WorkerPersonThumbnail struct {
	store          ports.WorkerPersonThumbnailStore
	config         ports.WorkerThumbnailImageConfig
	renderer       ports.WorkerThumbnailRenderer
	paths          ports.WorkerMediaPaths
	folders        ports.WorkerThumbnailFolders
	processInvalid bool
}

// NewWorkerPersonThumbnail 借用各资源和原IMMICH_PROCESS_INVALID_IMAGES值，构造不连接数据库或生成文件。
func NewWorkerPersonThumbnail(store ports.WorkerPersonThumbnailStore, config ports.WorkerThumbnailImageConfig, renderer ports.WorkerThumbnailRenderer, paths ports.WorkerMediaPaths, folders ports.WorkerThumbnailFolders, processInvalid bool) *WorkerPersonThumbnail {
	return &WorkerPersonThumbnail{store, config, renderer, paths, folders, processInvalid}
}

// workerThumbnailRawFilename 沿冻结上游raw扩展集合判断，不把HEIC等非RAW强制送内嵌提取。
func workerThumbnailRawFilename(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".3fr", ".ari", ".arw", ".cap", ".cin", ".cr2", ".cr3", ".crw", ".dcr", ".dng", ".erf", ".fff", ".iiq", ".k25", ".kdc", ".mrw", ".nef", ".nrw", ".orf", ".ori", ".pef", ".psd", ".raf", ".raw", ".rw2", ".rwl", ".sr2", ".srf", ".srw", ".x3f":
		return true
	}
	return false
}

// workerPersonCrop 保留原clamp、Math.round中心、10%外扩和边界最小半径，不对非法旧尺寸擅自兜底。
func workerPersonCrop(data ports.WorkerPersonThumbnailData, width, height int) domain.FaceEdit {
	clamp := func(value, maximum float64) float64 { return math.Min(math.Max(value, 0), maximum) }
	x1, y1, x2, y2 := clamp(data.X1, data.OldWidth), clamp(data.Y1, data.OldHeight), clamp(data.X2, data.OldWidth), clamp(data.Y2, data.OldHeight)
	sx, sy := float64(width)/data.OldWidth, float64(height)/data.OldHeight
	halfWidth, halfHeight := sx*(x2-x1)/2, sy*(y2-y1)/2
	middleX, middleY := math.Floor(sx*x1+halfWidth+0.5), math.Floor(sy*y1+halfHeight+0.5)
	target := math.Floor(math.Max(halfWidth, halfHeight) * 1.1)
	half := math.Min(math.Min(middleX-math.Max(0, middleX-target), middleY-math.Max(0, middleY-target)), math.Min(math.Min(float64(width)-1, middleX+target)-middleX, math.Min(float64(height)-1, middleY+target)-middleY))
	return domain.FaceEdit{Action: "crop", Parameters: domain.FaceEditParameters{X: middleX - half, Y: middleY - half, Width: half * 2, Height: half * 2}}
}

// HandleWorkerJob 在ctx下执行完整人物读取/选图/解码/裁剪/JPEG写入/人物路径提交，成功才返回原success。
// 临时内嵌图和像素在所有路径回收，输出失败不擅自删除原路径或已存在派生文件。
func (s *WorkerPersonThumbnail) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (outcome domain.WorkerJobOutcome, err error) {
	if job.Queue != "thumbnailGeneration" || job.Name != "PersonGenerateThumbnail" {
		return "", errors.New("unsupported worker person thumbnail job")
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	var data struct{ OwnerID, PersonGroupID string }
	if err = json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	image, err := s.config.WorkerThumbnailImagePolicy(ctx)
	if err != nil {
		return "", err
	}
	person, err := s.store.WorkerPersonThumbnailData(ctx, data.OwnerID, data.PersonGroupID)
	if err != nil {
		return "", err
	}
	if person == nil {
		return domain.WorkerJobFailed, nil
	}
	input := person.OriginalPath
	var orientation *string
	if person.Type == "VIDEO" {
		if person.PreviewPath == nil || *person.PreviewPath == "" {
			return domain.WorkerJobFailed, nil
		}
		input = *person.PreviewPath
	} else if image.ExtractEmbedded && workerThumbnailRawFilename(person.OriginalPath) {
		extracted, extractErr := s.renderer.ExtractWorkerThumbnail(ctx, person.OriginalPath)
		if extractErr != nil {
			return "", extractErr
		}
		if extracted != nil {
			defer func() {
				if cleanupErr := extracted.Release(); cleanupErr != nil {
					err = errors.Join(err, cleanupErr)
				}
			}()
			info, inspectErr := s.renderer.InspectWorkerThumbnail(ctx, extracted.Path)
			if inspectErr != nil {
				return "", inspectErr
			}
			if min(info.Width, info.Height) >= image.Preview.Size {
				input = extracted.Path
				orientation = person.ExifOrientation
			}
		}
	}
	pixels, err := s.renderer.DecodeWorkerThumbnail(ctx, input, ports.WorkerThumbnailDecodeOptions{Colorspace: image.Colorspace, ProcessInvalidImages: s.processInvalid, Orientation: orientation})
	if err != nil {
		return "", err
	}
	defer func() {
		if cleanupErr := pixels.Release(); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	path := s.paths.WorkerPersonThumbnailPath(data.PersonGroupID, data.OwnerID)
	if err = s.folders.EnsureWorkerFolders(ctx, path); err != nil {
		return "", err
	}
	crop := workerPersonCrop(*person, pixels.Width, pixels.Height)
	if _, err = s.renderer.RenderWorkerThumbnail(ctx, pixels, ports.WorkerThumbnailRenderOptions{Colorspace: image.Colorspace, Format: "jpeg", Quality: image.Thumbnail.Quality, Progressive: false, Size: 250, DecodingTier: 4, Edits: []domain.FaceEdit{crop}}, path); err != nil {
		return "", err
	}
	if err = s.store.SaveWorkerPersonThumbnail(ctx, data.OwnerID, data.PersonGroupID, path); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
