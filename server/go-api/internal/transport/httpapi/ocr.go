package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// ocrRoutes 注册原资产 OCR 读取入口；API key 沿用 asset.read，而非新增自定义 scope。
func (s *Server) ocrRoutes(r chi.Router) {
	s.route(r, "GET", "/api/assets/{id}/ocr", "asset.read", false, s.assetOCR)
}

// assetOCR 验证 actor/r 的资源 UUID，向 w 输出真实公开 OCR 字段；非有限坐标按源 JSON.stringify 映射 null。
func (s *Server) assetOCR(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	rows, e := s.ocr.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, box := range rows {
		out = append(out, map[string]any{"isVisible": box.Visible, "updatedAt": dateTime(box.UpdatedAt), "updateId": box.UpdateID, "id": box.ID, "assetId": box.AssetID, "text": box.Text, "boxScore": box.BoxScore, "textScore": box.TextScore, "x1": faceNumber(box.X1), "y1": faceNumber(box.Y1), "x2": faceNumber(box.X2), "y2": faceNumber(box.Y2), "x3": faceNumber(box.X3), "y3": faceNumber(box.Y3), "x4": faceNumber(box.X4), "y4": faceNumber(box.Y4)})
	}
	writeJSON(w, 200, out)
	return nil
}
