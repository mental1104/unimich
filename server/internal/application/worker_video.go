package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"strings"
	"time"
)

// WorkerVideo 迁移两个原离线转码主体；HLS实验开关最先skip，角色默认停用保留在队列生产/装配边界。
type WorkerVideo struct {
	store           ports.WorkerVideoStore
	config          ports.WorkerVideoConfig
	renderer        ports.WorkerVideoRenderer
	paths           ports.WorkerMediaPaths
	folders         ports.WorkerThumbnailFolders
	jobs            ports.WorkerVideoJobs
	cleanup         ports.AssetFileJobs
	interfaces      ports.WorkerVideoInterfaces
	experimentalHLS bool
	clock           func() time.Time
}

// NewWorkerVideo 借用资源与一次启动探测快照；构造不扫描、不连接硬件、不启动默认停用队列。
func NewWorkerVideo(store ports.WorkerVideoStore, config ports.WorkerVideoConfig, renderer ports.WorkerVideoRenderer, paths ports.WorkerMediaPaths, folders ports.WorkerThumbnailFolders, jobs ports.WorkerVideoJobs, cleanup ports.AssetFileJobs, interfaces ports.WorkerVideoInterfaces, experimentalHLS bool, clock func() time.Time) *WorkerVideo {
	return &WorkerVideo{store, config, renderer, paths, folders, jobs, cleanup, interfaces, experimentalHLS, clock}
}

// WorkerVideoPolicy 在ctx下读取原共享缓存，完整离线字段只作类型投影，不维护另一份默认配置。
func (s *ServerInfo) WorkerVideoPolicy(ctx context.Context) (ports.WorkerVideoPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, true)
	if err != nil {
		return ports.WorkerVideoPolicy{}, err
	}
	raw, err := json.Marshal(configValue(value, "ffmpeg"))
	if err != nil {
		return ports.WorkerVideoPolicy{}, err
	}
	var policy ports.WorkerVideoPolicy
	if err = json.Unmarshal(raw, &policy); err != nil {
		return ports.WorkerVideoPolicy{}, err
	}
	if policy.Accel == "" || policy.Transcode == "" || policy.TargetVideoCodec == "" || policy.TargetAudioCodec == "" {
		return policy, errors.New("invalid worker video configuration")
	}
	return policy, nil
}

// queue 在ctx下先检查原停用策略，再写账本和addBulk；失败仅尽力标记本批，不撤回先前提交。
func (s *WorkerVideo) queue(ctx context.Context, ids []string) error {
	if !s.jobs.WorkerVideoQueueEnabled() || len(ids) == 0 {
		return nil
	}
	if err := s.store.QueueWorkerVideoTasks(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
		return err
	}
	if err := s.jobs.QueueWorkerVideos(ctx, ids); err != nil {
		for _, id := range ids {
			_ = s.store.FailWorkerVideoTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// HandleWorkerJob 保留实验HLS的零业务副作用skip、原批量流和单视频查询；不在本主体启动consumer或角色。
func (s *WorkerVideo) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "videoConversion" || (job.Name != "AssetEncodeVideo" && job.Name != "AssetEncodeVideoQueueAll") {
		return "", errors.New("unsupported worker video job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.experimentalHLS {
		return domain.WorkerJobSkipped, nil
	}
	var data struct {
		ID    string
		Force any
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	if job.Name == "AssetEncodeVideoQueueAll" {
		batch := make([]string, 0, 1000)
		for id, err := range s.store.WorkerVideoAssets(ctx, workerPayloadTruthy(data.Force)) {
			if err != nil {
				return "", err
			}
			batch = append(batch, id)
			if len(batch) == 1000 {
				if err = s.queue(ctx, batch); err != nil {
					return "", err
				}
				batch = make([]string, 0, 1000)
			}
		}
		if err := s.queue(ctx, batch); err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, ctx.Err()
	}
	asset, err := s.store.WorkerVideoAsset(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if asset == nil {
		return domain.WorkerJobFailed, nil
	}
	output := s.paths.WorkerEncodedVideoPath(asset.ID, asset.OwnerID)
	if err = s.folders.EnsureWorkerFolders(ctx, output); err != nil {
		return "", err
	}
	if asset.Video == nil || asset.Format == nil || asset.Video.Width == 0 || asset.Video.Height == 0 {
		return domain.WorkerJobFailed, nil
	}
	policy, err := s.config.WorkerVideoPolicy(ctx)
	if err != nil {
		return "", err
	}
	target, err := WorkerVideoTranscodeTarget(policy, *asset.Video, asset.Audio)
	if err != nil {
		return "", err
	}
	if target == ports.WorkerVideoNone && !WorkerVideoRemuxRequired(policy, *asset.Format) {
		for _, file := range asset.Files {
			if file.Type == "encoded_video" && !file.IsEdited {
				if err = s.cleanup.DeleteAssetFiles(ctx, []string{file.Path}); err != nil {
					return "", err
				}
				if err = s.store.DeleteWorkerVideoFile(ctx, file.ID); err != nil {
					return "", err
				}
				break
			}
		}
		return domain.WorkerJobSkipped, nil
	}
	command, err := BuildWorkerVideoCommand(policy, s.interfaces, target, *asset.Video, asset.Audio)
	if err != nil {
		return "", err
	}
	if err = s.renderer.RenderWorkerVideo(ctx, asset.OriginalPath, output, command); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if policy.Accel == "disabled" {
			return domain.WorkerJobFailed, nil
		}
		partialSuccess := false
		if policy.AccelDecode {
			policy.AccelDecode = false
			command, err = BuildWorkerVideoCommand(policy, s.interfaces, target, *asset.Video, asset.Audio)
			if err == nil {
				err = s.renderer.RenderWorkerVideo(ctx, asset.OriginalPath, output, command)
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			partialSuccess = err == nil
		}
		if !partialSuccess {
			policy.Accel = "disabled"
			command, err = BuildWorkerVideoCommand(policy, s.interfaces, target, *asset.Video, asset.Audio)
			if err != nil {
				return "", err
			}
			if err = s.renderer.RenderWorkerVideo(ctx, asset.OriginalPath, output, command); err != nil {
				return "", err
			}
		}
	}
	if err = s.store.UpsertWorkerVideoFile(ctx, asset.ID, output); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

// WorkerVideoTranscodeTarget 保留原策略：音频只检查accepted codec，视频额外检查像素格式/短边或码率。
func WorkerVideoTranscodeTarget(policy ports.WorkerVideoPolicy, video ports.WorkerVideoStream, audio *ports.WorkerVideoAudio) (ports.WorkerVideoTarget, error) {
	audioRequired := false
	videoRequired := false
	switch policy.Transcode {
	case "disabled":
	case "all":
		audioRequired = audio != nil
		videoRequired = true
	case "required", "optimal", "bitrate":
		audioRequired = audio != nil && !workerVideoContains(policy.AcceptedAudioCodecs, audio.CodecName)
		videoRequired = !workerVideoContains(policy.AcceptedVideoCodecs, video.CodecName) || !strings.HasSuffix(video.PixelFormat, "420p")
		if policy.Transcode == "optimal" {
			videoRequired = videoRequired || policy.TargetResolution != "original" && float64(min(video.Width, video.Height)) > workerVideoInteger(policy.TargetResolution)
		}
		if policy.Transcode == "bitrate" {
			limit := workerVideoInteger(policy.MaxBitrate)
			if math.IsNaN(limit) {
				limit = 0
			}
			lower := strings.ToLower(policy.MaxBitrate)
			if strings.HasSuffix(lower, "k") {
				limit *= 1000
			} else if strings.HasSuffix(lower, "m") {
				limit *= 1e6
			}
			videoRequired = videoRequired || limit > 0 && float64(video.Bitrate) > limit
		}
	default:
		return "", errors.New("Unsupported transcode policy: " + policy.Transcode)
	}
	if audioRequired && videoRequired {
		return ports.WorkerVideoAll, nil
	}
	if audioRequired {
		return ports.WorkerVideoAudioTarget, nil
	}
	if videoRequired {
		return ports.WorkerVideoVideoTarget, nil
	}
	return ports.WorkerVideoNone, nil
}

// WorkerVideoRemuxRequired 保留原MP4始终可接受、MOV/WebM长名映射及disabled完全跳过，不按后缀猜容器。
func WorkerVideoRemuxRequired(policy ports.WorkerVideoPolicy, format ports.WorkerVideoFormat) bool {
	if policy.Transcode == "disabled" {
		return false
	}
	name := format.FormatName
	switch format.FormatLongName {
	case "QuickTime / MOV":
		name = "mov"
	case "Matroska / WebM":
		name = "webm"
	}
	return name != "mp4" && !workerVideoContains(policy.AcceptedContainers, name)
}
