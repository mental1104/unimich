package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// OCRStore 只读取原 worker 的实际 OCR 行及原图/编辑坐标系，不在 API 中运行识别或插入伪结果。
type OCRStore interface {
	// AssetOCR 在 ctx 下读取 assetID 的 visible 行，缺失行返回空列表。
	AssetOCR(ctx context.Context, assetID string) ([]domain.OCRBox, error)
	// FaceFrame 复用同一原 EXIF/编辑投影，HasEXIF=false 对齐原 getForOcr 内连接缺失。
	FaceFrame(ctx context.Context, assetID string) (domain.FaceFrame, error)
}
