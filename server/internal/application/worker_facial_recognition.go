package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// WorkerFacialRecognition 迁移原两个识别主体，复用PersonCleanup；不接管完整角色或模型初始化。
type WorkerFacialRecognition struct {
	store   ports.WorkerFacialRecognitionStore
	config  ports.WorkerFacialRecognitionConfig
	jobs    ports.WorkerFacialRecognitionJobs
	cleanup ports.WorkerJobHandler
	clock   func() time.Time
}

// NewWorkerFacialRecognition 借用角色共享依赖，clock 只用于批量lastRun；构造不连接队列或数据库。
func NewWorkerFacialRecognition(store ports.WorkerFacialRecognitionStore, config ports.WorkerFacialRecognitionConfig, jobs ports.WorkerFacialRecognitionJobs, cleanup ports.WorkerJobHandler, clock func() time.Time) *WorkerFacialRecognition {
	return &WorkerFacialRecognition{store, config, jobs, cleanup, clock}
}

// WorkerFacialRecognitionPolicy 在ctx下投影共享配置，避免把配置读取错误隐藏为停用。
func (s *ServerInfo) WorkerFacialRecognitionPolicy(ctx context.Context, cached bool) (ports.WorkerFacialRecognitionPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerFacialRecognitionPolicy{}, err
	}
	ml, a := configValue(value, "machineLearning", "enabled").(bool)
	face, b := configValue(value, "machineLearning", "facialRecognition", "enabled").(bool)
	distance, c := configValue(value, "machineLearning", "facialRecognition", "maxDistance").(float64)
	count, d := configValue(value, "machineLearning", "facialRecognition", "minFaces").(float64)
	if !a || !b || !c || !d {
		return ports.WorkerFacialRecognitionPolicy{}, errors.New("invalid worker facial recognition configuration")
	}
	return ports.WorkerFacialRecognitionPolicy{Enabled: ml && face, MaxDistance: distance, MinFaces: count}, nil
}

// HandleWorkerJob 在ctx下对两个任务均先取得原900锁，停用不能跳过锁/缓存语义。
func (s *WorkerFacialRecognition) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "facialRecognition" || (job.Name != "FacialRecognition" && job.Name != "FacialRecognitionQueueAll") {
		return "", errors.New("unsupported worker facial recognition job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		ID, ClusterGroupID       string
		Force, Nightly, Deferred any
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	var outcome domain.WorkerJobOutcome
	err := s.store.WithWorkerFacialRecognitionLock(ctx, func() error {
		policy, err := s.config.WorkerFacialRecognitionPolicy(ctx, job.Name != "FacialRecognitionQueueAll")
		if err != nil {
			return err
		}
		if !policy.Enabled {
			outcome = domain.WorkerJobSkipped
			return nil
		}
		if job.Name == "FacialRecognitionQueueAll" {
			outcome, err = s.queueAll(ctx, workerPayloadTruthy(data.Force), workerPayloadTruthy(data.Nightly), data.ClusterGroupID)
		} else {
			outcome, err = s.recognize(ctx, data.ID, workerPayloadTruthy(data.Deferred), policy)
			// 仅最终匹配结论算完成；首次延后仍需下一轮。取消不覆盖已有证据。
			if ctx.Err() == nil {
				status := "completed"
				if err != nil || outcome == domain.WorkerJobFailed {
					status = "failed"
				} else if outcome == recognitionDeferred {
					status = "queued"
					outcome = domain.WorkerJobSkipped
				}
				if writeErr := s.store.RecordWorkerRecognition(ctx, data.ID, status); writeErr != nil {
					return errors.Join(err, writeErr)
				}
			}
		}
		return err
	})
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	return outcome, nil
}

// queueAll 在锁内等待原上游active清空，nightly比较保留原字符串的字典序，不能悄悄改成时间解析比较。
func (s *WorkerFacialRecognition) queueAll(ctx context.Context, force, nightly bool, cluster string) (domain.WorkerJobOutcome, error) {
	if err := s.jobs.WaitWorkerRecognitionUpstream(ctx); err != nil {
		return "", err
	}
	if nightly {
		last, err := s.store.WorkerRecognitionLastRun(ctx)
		if err != nil {
			return "", err
		}
		latest, err := s.store.WorkerRecognitionLatestFaceDate(ctx)
		if err != nil {
			return "", err
		}
		if last != nil && *last != "" && latest != nil && *latest != "" && *last > *latest {
			return domain.WorkerJobSkipped, nil
		}
	}
	waiting, err := s.jobs.WaitingWorkerRecognitionJobs(ctx)
	if err != nil {
		return "", err
	}
	if force {
		if err = s.store.UnassignWorkerRecognitionFaces(ctx, cluster); err != nil {
			return "", err
		}
		if _, err = s.cleanup.HandleWorkerJob(ctx, ports.QueuedJob{Name: "PersonCleanup", Queue: "backgroundTask"}); err != nil {
			return "", err
		}
		if err = s.store.VacuumWorkerFacialRecognition(ctx); err != nil {
			return "", err
		}
	} else if waiting > 0 {
		return domain.WorkerJobSkipped, nil
	}
	if err = s.store.PrewarmWorkerRecognitionFaces(ctx); err != nil {
		return "", err
	}
	lastRun := s.clock().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	batch := make([]string, 0, 1000)
	for id, err := range s.store.WorkerRecognitionFaces(ctx, force, cluster) {
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		batch = append(batch, id)
		if len(batch) == 1000 {
			if err = s.jobs.QueueWorkerRecognitionBatch(ctx, batch); err != nil {
				return "", err
			}
			batch = make([]string, 0, 1000)
		}
	}
	if len(batch) > 0 {
		if err = s.jobs.QueueWorkerRecognitionBatch(ctx, batch); err != nil {
			return "", err
		}
	}
	if err = s.store.SetWorkerRecognitionLastRun(ctx, lastRun); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}

const recognitionDeferred domain.WorkerJobOutcome = "recognition-deferred"

// recognize 保留核心/非核心及只defer一次的规则；group、person、缩略图、归属是原有独立提交边界。
func (s *WorkerFacialRecognition) recognize(ctx context.Context, id string, deferred bool, policy ports.WorkerFacialRecognitionPolicy) (domain.WorkerJobOutcome, error) {
	face, err := s.store.WorkerRecognitionFace(ctx, id)
	if err != nil {
		return "", err
	}
	if face == nil || face.Asset == nil {
		return domain.WorkerJobFailed, nil
	}
	if face.SourceType != "machine-learning" {
		return domain.WorkerJobSkipped, nil
	}
	if face.Embedding == nil || *face.Embedding == "" {
		return domain.WorkerJobFailed, nil
	}
	if face.PersonGroupID != nil && *face.PersonGroupID != "" {
		return domain.WorkerJobSkipped, nil
	}
	search := ports.WorkerRecognitionSearch{ClusterGroupID: face.Asset.ClusterGroupID, Embedding: *face.Embedding, MaxDistance: policy.MaxDistance, NumResults: policy.MinFaces, MinBirthDate: face.Asset.FileCreatedAt}
	matches, err := s.store.SearchWorkerRecognitionFaces(ctx, search)
	if err != nil {
		return "", err
	}
	if policy.MinFaces > 1 && len(matches) <= 1 {
		return domain.WorkerJobSkipped, nil
	}
	core := float64(len(matches)) >= policy.MinFaces && face.Asset.Visibility == "timeline"
	if !core && !deferred {
		if err = s.jobs.DeferWorkerRecognitionFace(ctx, id); err != nil {
			return "", err
		}
		return recognitionDeferred, nil
	}
	group := ""
	for _, match := range matches {
		if match.PersonGroupID != nil && *match.PersonGroupID != "" {
			group = *match.PersonGroupID
			break
		}
	}
	if group == "" {
		search.NumResults = 1
		search.HasPerson = true
		found, err := s.store.SearchWorkerRecognitionFaces(ctx, search)
		if err != nil {
			return "", err
		}
		if len(found) > 0 && found[0].PersonGroupID != nil {
			group = *found[0].PersonGroupID
		}
	}
	if group == "" && core {
		group, err = s.store.CreateWorkerRecognitionGroup(ctx, face.Asset.OwnerID)
		if err != nil {
			return "", err
		}
	}
	if group == "" {
		return domain.WorkerJobSkipped, nil
	}
	exists, err := s.store.WorkerRecognitionPersonExists(ctx, face.Asset.OwnerID, group)
	if err != nil {
		return "", err
	}
	if !exists {
		if err = s.store.CreateWorkerRecognitionPerson(ctx, face.Asset.OwnerID, group, face.ID); err != nil {
			return "", err
		}
		if err = s.jobs.QueueWorkerRecognitionThumbnail(ctx, face.Asset.OwnerID, group); err != nil {
			return "", err
		}
	}
	if err = s.store.AssignWorkerRecognitionFace(ctx, id, group); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
