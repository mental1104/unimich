package machinelearning

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
)

// DetectWorkerFaces 在 ctx 下复用共享图片协议和故障转移；model/minScore 仅出现在原 detection 配置。
func (s *TextEncoder) DetectWorkerFaces(ctx context.Context, path string, policy ports.WorkerFaceDetectionPolicy) (ports.WorkerDetectedFaces, error) {
	entries := map[string]any{"facial-recognition": map[string]any{"detection": map[string]any{"modelName": policy.ModelName, "options": map[string]any{"minScore": policy.MinScore}}, "recognition": map[string]any{"modelName": policy.ModelName}}}
	raw, err := s.predictWorkerImage(ctx, path, entries)
	if err != nil {
		return ports.WorkerDetectedFaces{}, err
	}
	var result struct {
		ImageHeight, ImageWidth float64
		Faces                   *[]ports.WorkerDetectedFace `json:"facial-recognition"`
	}
	if err = json.Unmarshal(raw, &result); err != nil || result.Faces == nil {
		return ports.WorkerDetectedFaces{}, errors.New("invalid machine learning face detection response")
	}
	return ports.WorkerDetectedFaces{ImageHeight: result.ImageHeight, ImageWidth: result.ImageWidth, Faces: *result.Faces}, nil
}
