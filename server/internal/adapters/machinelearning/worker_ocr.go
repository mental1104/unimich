package machinelearning

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerOCR 在 ctx 下读取 path 的合成或实际 preview 并复用现有健康故障转移；policy 只决定原 OCR 模型参数。
// JSON 成功后才提取 ocr，不因形状错误改用第二端点；返回数组保持源顺序，不归一化坐标。
func (s *TextEncoder) WorkerOCR(ctx context.Context, path string, policy ports.WorkerOCRPolicy) (ports.WorkerOCRResult, error) {
	entries := map[string]any{"ocr": map[string]any{"detection": map[string]any{"modelName": policy.ModelName, "options": map[string]any{"minScore": policy.MinDetectionScore, "maxResolution": policy.MaxResolution}}, "recognition": map[string]any{"modelName": policy.ModelName, "options": map[string]any{"minScore": policy.MinRecognitionScore}}}}
	raw, err := s.predictWorkerImage(ctx, path, entries)
	if err != nil {
		return ports.WorkerOCRResult{}, err
	}
	var response struct {
		OCR *ports.WorkerOCRResult `json:"ocr"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return ports.WorkerOCRResult{}, err
	}
	if response.OCR == nil || response.OCR.Text == nil {
		return ports.WorkerOCRResult{}, errors.New("invalid machine learning OCR response")
	}
	return *response.OCR, nil
}
