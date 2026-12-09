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

// WorkerFaceDetection 承担原检测两个主体；cleanup 借用已迁移的人物清理，不拥有文件或角色生命周期。
type WorkerFaceDetection struct {
	store   ports.WorkerFaceDetectionStore
	config  ports.WorkerFaceDetectionConfig
	jobs    ports.WorkerFaceDetectionJobs
	encoder ports.WorkerFaceDetectionEncoder
	cleanup ports.WorkerJobHandler
	clock   func() time.Time
	uuid    func() (string, error)
}

// NewWorkerFaceDetection 借用各依赖；uuid 只在新检测框没有匹配旧脸时调用。
func NewWorkerFaceDetection(store ports.WorkerFaceDetectionStore, config ports.WorkerFaceDetectionConfig, jobs ports.WorkerFaceDetectionJobs, encoder ports.WorkerFaceDetectionEncoder, cleanup ports.WorkerJobHandler, clock func() time.Time, uuid func() (string, error)) *WorkerFaceDetection {
	return &WorkerFaceDetection{store, config, jobs, encoder, cleanup, clock, uuid}
}

// WorkerFaceDetectionPolicy 在 ctx 下投影共享完整配置；必要类型不合法时传播错误，不按停用处理。
func (s *ServerInfo) WorkerFaceDetectionPolicy(ctx context.Context, cached bool) (ports.WorkerFaceDetectionPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerFaceDetectionPolicy{}, err
	}
	ml, a := configValue(value, "machineLearning", "enabled").(bool)
	face, b := configValue(value, "machineLearning", "facialRecognition", "enabled").(bool)
	model, c := configValue(value, "machineLearning", "facialRecognition", "modelName").(string)
	score, d := configValue(value, "machineLearning", "facialRecognition", "minScore").(float64)
	if !a || !b || !c || !d {
		return ports.WorkerFaceDetectionPolicy{}, errors.New("invalid worker face detection configuration")
	}
	return ports.WorkerFaceDetectionPolicy{Enabled: ml && face, ModelName: model, MinScore: score}, nil
}

// queueFaceBatch 保留先账本后入队，失败尽力逐项标记当前批次，不回滚既往批次。
func (s *WorkerFaceDetection) queueFaceBatch(ctx context.Context, ids []string) error {
	if err := s.store.QueueWorkerFaceDetectionTasks(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
		return err
	}
	if err := s.jobs.QueueWorkerFaceDetection(ctx, ids); err != nil {
		for _, id := range ids {
			_ = s.store.FailWorkerFaceDetectionTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// HandleWorkerJob 在 ctx 下执行原任务；force 缺省、显式 false 和其他假值必须分开，避免漏扫或额外清理。
func (s *WorkerFaceDetection) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "faceDetection" || (job.Name != "AssetDetectFaces" && job.Name != "AssetDetectFacesQueueAll") {
		return "", errors.New("unsupported worker face detection job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	all := job.Name == "AssetDetectFacesQueueAll"
	policy, err := s.config.WorkerFaceDetectionPolicy(ctx, !all)
	if err != nil {
		return "", err
	}
	if !policy.Enabled {
		return domain.WorkerJobSkipped, nil
	}
	if all {
		raw, exists := data["force"]
		var force any
		if exists {
			if err = json.Unmarshal(raw, &force); err != nil {
				return "", err
			}
		}
		if workerPayloadTruthy(force) {
			if err = s.store.DeleteWorkerMachineLearningFaces(ctx); err != nil {
				return "", err
			}
			if _, err = s.cleanup.HandleWorkerJob(ctx, ports.QueuedJob{Name: "PersonCleanup", Queue: "backgroundTask"}); err != nil {
				return "", err
			}
			if err = s.store.VacuumWorkerFaceDetection(ctx); err != nil {
				return "", err
			}
		}
		explicitFalse := false
		if value, ok := force.(bool); ok {
			explicitFalse = !value
		}
		batch := make([]string, 0, 1000)
		for id, err := range s.store.WorkerFaceDetectionAssets(ctx, explicitFalse) {
			if err != nil {
				return "", err
			}
			if err = ctx.Err(); err != nil {
				return "", err
			}
			batch = append(batch, id)
			if len(batch) == 1000 {
				if err = s.queueFaceBatch(ctx, batch); err != nil {
					return "", err
				}
				batch = make([]string, 0, 1000)
			}
		}
		if len(batch) > 0 {
			if err = s.queueFaceBatch(ctx, batch); err != nil {
				return "", err
			}
		}
		if !exists {
			if err = s.jobs.QueueWorkerFacePersonCleanup(ctx); err != nil {
				return "", err
			}
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, nil
	}
	var id string
	if err = json.Unmarshal(data["id"], &id); err != nil {
		return "", err
	}
	asset, err := s.store.WorkerFaceDetectionAsset(ctx, id)
	if err != nil {
		return "", err
	}
	if asset == nil || asset.Preview == nil {
		return domain.WorkerJobFailed, nil
	}
	if asset.Visibility == "hidden" {
		return domain.WorkerJobSkipped, nil
	}
	detected, err := s.encoder.DetectWorkerFaces(ctx, *asset.Preview, policy)
	if err != nil {
		return "", err
	}
	return s.applyFaces(ctx, *asset, detected)
}

// workerDetectionIoU 按原比例坐标计算 IoU；零尺寸产生 NaN/Infinity，不钳制异常框或增加阈值容差。
func workerDetectionIoU(face ports.WorkerExistingDetectionFace, box ports.WorkerDetectedFaceBox, width, height float64) float64 {
	x1, y1, x2, y2 := face.BoundingBoxX1/face.ImageWidth, face.BoundingBoxY1/face.ImageHeight, face.BoundingBoxX2/face.ImageWidth, face.BoundingBoxY2/face.ImageHeight
	nx1, ny1, nx2, ny2 := box.X1/width, box.Y1/height, box.X2/width, box.Y2/height
	intersection := math.Max(0, math.Min(x2, nx2)-math.Max(x1, nx1)) * math.Max(0, math.Min(y2, ny2)-math.Max(y1, ny1))
	return intersection / ((x2-x1)*(y2-y1) + (nx2-nx1)*(ny2-ny1) - intersection)
}

// applyFaces 保留原 Set 的顺序及 ML 首次命中不补向量的特殊分支；写库和下游失败都允许原有界重试。
func (s *WorkerFaceDetection) applyFaces(ctx context.Context, asset ports.WorkerFaceDetectionAsset, detected ports.WorkerDetectedFaces) (domain.WorkerJobOutcome, error) {
	ml := map[string]bool{}
	for _, face := range asset.Faces {
		if face.SourceType == "machine-learning" {
			ml[face.ID] = true
		}
	}
	added := []ports.WorkerDetectionFaceInsert{}
	embeddings := []ports.WorkerDetectionEmbedding{}
	for _, face := range detected.Faces {
		var match *ports.WorkerExistingDetectionFace
		for i := range asset.Faces {
			old := &asset.Faces[i]
			if workerDetectionIoU(*old, face.BoundingBox, detected.ImageWidth, detected.ImageHeight) > 0.5 {
				if match == nil {
					match = old
				}
				if old.SourceType != "machine-learning" {
					match = old
					break
				}
			}
		}
		if match != nil {
			if ml[match.ID] {
				delete(ml, match.ID)
			} else {
				embeddings = append(embeddings, ports.WorkerDetectionEmbedding{FaceID: match.ID, Embedding: face.Embedding})
			}
		} else {
			id, err := s.uuid()
			if err != nil {
				return "", err
			}
			added = append(added, ports.WorkerDetectionFaceInsert{ID: id, AssetID: asset.ID, ImageWidth: detected.ImageWidth, ImageHeight: detected.ImageHeight, BoundingBoxX1: face.BoundingBox.X1, BoundingBoxY1: face.BoundingBox.Y1, BoundingBoxX2: face.BoundingBox.X2, BoundingBoxY2: face.BoundingBox.Y2})
			embeddings = append(embeddings, ports.WorkerDetectionEmbedding{FaceID: id, Embedding: face.Embedding})
		}
	}
	removed := []string{}
	for _, face := range asset.Faces {
		if ml[face.ID] {
			removed = append(removed, face.ID)
		}
	}
	if len(added)+len(removed)+len(embeddings) > 0 {
		if err := s.store.RefreshWorkerDetectedFaces(ctx, added, removed, embeddings); err != nil {
			return "", err
		}
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, face := range added {
		ids = append(ids, face.ID)
		seen[face.ID] = true
	}
	for _, face := range asset.Faces {
		if face.SourceType == "machine-learning" && (face.PersonGroupID == nil || *face.PersonGroupID == "") && !ml[face.ID] && !seen[face.ID] {
			ids = append(ids, face.ID)
			seen[face.ID] = true
		}
	}
	if len(added) > 0 || len(ids) > 0 {
		if err := s.jobs.QueueWorkerFaceRecognition(ctx, len(added) > 0, ids); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.store.MarkWorkerFacesDetected(ctx, asset.ID, s.clock().Truncate(time.Millisecond)); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
