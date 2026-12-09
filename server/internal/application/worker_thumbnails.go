package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"time"
)

// WorkerThumbnailsQueueAll 迁移原完整批量任务；实际图像渲染主体在同一流水线继续迁移，不能由本任务宣称接管。
type WorkerThumbnailsQueueAll struct {
	store  ports.WorkerThumbnailsStore
	config ports.WorkerThumbnailsConfig
	jobs   ports.WorkerThumbnailsJobs
	clock  func() time.Time
}

// WorkerThumbnailImagePolicy 在ctx下读取原完整image缓存配置；fullsize没有resize尺寸，其他字段不另设默认值。
func (s *ServerInfo) WorkerThumbnailImagePolicy(ctx context.Context) (ports.WorkerThumbnailImagePolicy, error) {
	value, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return ports.WorkerThumbnailImagePolicy{}, err
	}
	colorspace, a := configValue(value, "image", "colorspace").(string)
	extract, b := configValue(value, "image", "extractEmbedded").(bool)
	enabled, c := configValue(value, "image", "fullsize", "enabled").(bool)
	if !a || !b || !c {
		return ports.WorkerThumbnailImagePolicy{}, errors.New("invalid worker image configuration")
	}
	read := func(name string, sized bool) (ports.WorkerThumbnailEncoding, error) {
		format, a := configValue(value, "image", name, "format").(string)
		quality, b := configValue(value, "image", name, "quality").(float64)
		progressive, c := configValue(value, "image", name, "progressive").(bool)
		if !a || !b || !c || math.IsNaN(quality) || math.IsInf(quality, 0) {
			return ports.WorkerThumbnailEncoding{}, errors.New("invalid worker image encoding configuration")
		}
		options := ports.WorkerThumbnailEncoding{Format: format, Quality: int(quality), Progressive: progressive}
		if sized {
			size, ok := configValue(value, "image", name, "size").(float64)
			if !ok || math.IsNaN(size) || math.IsInf(size, 0) {
				return ports.WorkerThumbnailEncoding{}, errors.New("invalid worker image size configuration")
			}
			options.Size = int(size)
		}
		return options, nil
	}
	thumbnail, err := read("thumbnail", true)
	if err != nil {
		return ports.WorkerThumbnailImagePolicy{}, err
	}
	preview, err := read("preview", true)
	if err != nil {
		return ports.WorkerThumbnailImagePolicy{}, err
	}
	fullsize, err := read("fullsize", false)
	if err != nil {
		return ports.WorkerThumbnailImagePolicy{}, err
	}
	return ports.WorkerThumbnailImagePolicy{Colorspace: colorspace, ExtractEmbedded: extract, FullsizeEnabled: enabled, Thumbnail: thumbnail, Preview: preview, Fullsize: fullsize}, nil
}

// NewWorkerThumbnailsQueueAll 借用真实配置/存储/生产者和clock，构造不扫描资产或启动消费者。
func NewWorkerThumbnailsQueueAll(store ports.WorkerThumbnailsStore, config ports.WorkerThumbnailsConfig, jobs ports.WorkerThumbnailsJobs, clock func() time.Time) *WorkerThumbnailsQueueAll {
	return &WorkerThumbnailsQueueAll{store, config, jobs, clock}
}

// WorkerThumbnailsPolicy 在ctx下读取原共享缓存true，只投影原批量候选需要的fullsize开关。
func (s *ServerInfo) WorkerThumbnailsPolicy(ctx context.Context) (ports.WorkerThumbnailsPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return ports.WorkerThumbnailsPolicy{}, err
	}
	enabled, ok := configValue(value, "image", "fullsize", "enabled").(bool)
	if !ok {
		return ports.WorkerThumbnailsPolicy{}, errors.New("invalid worker thumbnail configuration")
	}
	return ports.WorkerThumbnailsPolicy{FullsizeEnabled: enabled}, nil
}

// dispatch 在ctx下仅给普通资产缩略图写原阶段账本，编辑/人物任务不能误写相同阶段。
func (s *WorkerThumbnailsQueueAll) dispatch(ctx context.Context, jobs []ports.WorkerThumbnailDispatch) error {
	if len(jobs) == 0 {
		return nil
	}
	ids := []string{}
	for _, job := range jobs {
		if job.Name == ports.WorkerThumbnailAsset {
			ids = append(ids, job.ID)
		}
	}
	if len(ids) > 0 {
		if err := s.store.QueueWorkerThumbnailTasks(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
			return err
		}
	}
	if err := s.jobs.QueueWorkerThumbnails(ctx, jobs); err != nil {
		for _, id := range ids {
			_ = s.store.FailWorkerThumbnailTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// assetBatch 保留force/edited分流和原逐资产任务顺序；相同资产force时可同时产生普通与编辑任务。
func (s *WorkerThumbnailsQueueAll) assetBatch(ctx context.Context, batch []ports.WorkerThumbnailCandidate, force bool) error {
	jobs := []ports.WorkerThumbnailDispatch{}
	for _, asset := range batch {
		if force || !asset.IsEdited {
			jobs = append(jobs, ports.WorkerThumbnailDispatch{Name: ports.WorkerThumbnailAsset, ID: asset.ID})
		}
		if asset.IsEdited {
			jobs = append(jobs, ports.WorkerThumbnailDispatch{Name: ports.WorkerThumbnailEdited, ID: asset.ID})
		}
	}
	return s.dispatch(ctx, jobs)
}

// peopleBatch 在ctx下为缺faceAssetId人物取原第一张有效脸并独立提交引用，任一更新失败不派发本人物批次。
func (s *WorkerThumbnailsQueueAll) peopleBatch(ctx context.Context, batch []ports.WorkerThumbnailPerson) error {
	jobs := []ports.WorkerThumbnailDispatch{}
	for _, person := range batch {
		if person.FaceAssetID == nil || *person.FaceAssetID == "" {
			face, err := s.store.WorkerThumbnailRandomFace(ctx, person.PersonGroupID)
			if err != nil {
				return err
			}
			if face == nil {
				continue
			}
			if err = s.store.SetWorkerThumbnailPersonFace(ctx, person.OwnerID, person.PersonGroupID, *face); err != nil {
				return err
			}
		}
		jobs = append(jobs, ports.WorkerThumbnailDispatch{Name: ports.WorkerThumbnailPersonJob, OwnerID: person.OwnerID, PersonGroupID: person.PersonGroupID})
	}
	return s.dispatch(ctx, jobs)
}

// HandleWorkerJob 在ctx下完整执行原资产流和人物流，保留每1000候选一批、配置true缓存以及部分提交。
func (s *WorkerThumbnailsQueueAll) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Name != "AssetGenerateThumbnailsQueueAll" || job.Queue != "thumbnailGeneration" {
		return "", errors.New("unsupported worker thumbnails queue job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct{ Force any }
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	policy, err := s.config.WorkerThumbnailsPolicy(ctx)
	if err != nil {
		return "", err
	}
	force := workerPayloadTruthy(data.Force)
	assets := make([]ports.WorkerThumbnailCandidate, 0, 1000)
	for asset, err := range s.store.WorkerThumbnailAssets(ctx, force, policy.FullsizeEnabled) {
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		assets = append(assets, asset)
		if len(assets) == 1000 {
			if err = s.assetBatch(ctx, assets, force); err != nil {
				return "", err
			}
			assets = make([]ports.WorkerThumbnailCandidate, 0, 1000)
		}
	}
	if len(assets) > 0 {
		if err = s.assetBatch(ctx, assets, force); err != nil {
			return "", err
		}
	}
	people := make([]ports.WorkerThumbnailPerson, 0, 1000)
	for person, err := range s.store.WorkerThumbnailPeople(ctx, force) {
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		people = append(people, person)
		if len(people) == 1000 {
			if err = s.peopleBatch(ctx, people); err != nil {
				return "", err
			}
			people = make([]ports.WorkerThumbnailPerson, 0, 1000)
		}
	}
	if len(people) > 0 {
		if err = s.peopleBatch(ctx, people); err != nil {
			return "", err
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
