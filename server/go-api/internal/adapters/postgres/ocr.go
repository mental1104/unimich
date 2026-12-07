package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// AssetOCR 在 ctx 下解码 assetID 的公开 PostgreSQL JSON，保留源 real 文本精度和原查询顺序，不额外加载 embedding。
func (s *MediaStore) AssetOCR(ctx context.Context, assetID string) ([]domain.OCRBox, error) {
	rows, e := s.q.AssetOCR(ctx, assetID)
	if e != nil {
		return nil, e
	}
	out := make([]domain.OCRBox, 0, len(rows))
	for _, raw := range rows {
		var box domain.OCRBox
		if e = json.Unmarshal(raw, &box); e != nil {
			return nil, e
		}
		out = append(out, box)
	}
	return out, nil
}
