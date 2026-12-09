package machinelearning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"mime/multipart"
	"net/textproto"
	"os"
)

// workerImageForm 读取 imagePath 合成原 entries/image 表单；文件读取失败不尝试端点，返回可重复发送的负载。
func workerImageForm(imagePath string, entries any) ([]byte, string, error) {
	raw, err := domain.FutoJSON(entries)
	if err != nil {
		return nil, "", err
	}
	image, err := os.ReadFile(imagePath)
	if err != nil {
		return nil, "", err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err = writer.WriteField("entries", string(raw)); err != nil {
		return nil, "", err
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="image"; filename="blob"`)
	header.Set("Content-Type", "application/octet-stream")
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, "", err
	}
	if _, err = part.Write(image); err != nil {
		return nil, "", err
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

// predictWorkerImage 在 ctx 下先读取一次文件，再沿共享健康顺序预测；成功 JSON 后由调用者解释模型字段。
// 文件错误在故障转移之前传播，HTTP/JSON 故障标记本端点失败并继续，取消不再发出新请求。
func (s *TextEncoder) predictWorkerImage(ctx context.Context, imagePath string, entries any) (json.RawMessage, error) {
	body, contentType, err := workerImageForm(imagePath, entries)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	if !s.configured || s.closed {
		s.mu.RUnlock()
		return nil, errors.New("Machine learning repository not been setup")
	}
	order := []string{}
	for _, healthy := range []bool{true, false} {
		for _, endpoint := range s.settings.URLs {
			known := !s.settings.AvailabilityEnabled || s.healthy[endpoint]
			if known == healthy {
				order = append(order, endpoint)
			}
		}
	}
	s.mu.RUnlock()
	for _, endpoint := range order {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := s.predict(ctx, endpoint, body, contentType)
		if err == nil {
			s.setHealthy(endpoint, true)
			return raw, nil
		}
		s.setHealthy(endpoint, false)
	}
	raw, _ := domain.FutoJSON(entries)
	return nil, fmt.Errorf("Machine learning request '%s' failed for all URLs", raw)
}

// EncodeWorkerSmartSearch 在 ctx 下请求原 clip.visual，返回服务端向量字符串；形状错误不故障转移。
func (s *TextEncoder) EncodeWorkerSmartSearch(ctx context.Context, path, modelName string) (string, error) {
	entries := map[string]any{"clip": map[string]any{"visual": map[string]any{"modelName": modelName}}}
	raw, err := s.predictWorkerImage(ctx, path, entries)
	if err != nil {
		return "", err
	}
	var result struct {
		Clip *string `json:"clip"`
	}
	if err = json.Unmarshal(raw, &result); err != nil || result.Clip == nil {
		return "", errors.New("invalid machine learning clip response")
	}
	return *result.Clip, nil
}
