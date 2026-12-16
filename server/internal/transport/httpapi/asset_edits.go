package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"net/http"
)

// assetEditRoutes 注册三个原编辑入口，scope 与资产所有权分别验证，不开放匿名共享写入。
func (s *Server) assetEditRoutes(r chi.Router) {
	s.route(r, "POST", "/api/fork/assets/{id}/crop-version", "asset.upload", false, s.cropVersion)
	s.route(r, "GET", "/api/assets/{id}/edits", "asset.edit.get", false, s.assetEditsGet)
	s.route(r, "PUT", "/api/assets/{id}/edits", "asset.edit.create", false, s.assetEditsReplace)
	s.route(r, "DELETE", "/api/assets/{id}/edits", "asset.edit.delete", false, s.assetEditsDelete)
}

// editInteger 验证 raw 必填的原 Zod 安全整数及 minimum/maximum，禁止 null、字符串、非有限值和浮点坐标。
func editInteger(raw json.RawMessage, minimum, maximum float64) (float64, bool) {
	var value float64
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
		return 0, false
	}
	return value, !math.IsInf(value, 0) && !math.IsNaN(value) && math.Trunc(value) == value && value >= minimum && value <= maximum
}

// parseAssetEdit 根据原 union 的 crop/rotate/mirror 顺序去掉未知字段，再检查 action 是否匹配；raw 是单项 DTO。
func parseAssetEdit(raw map[string]json.RawMessage) (domain.AssetEdit, error) {
	var action string
	if json.Unmarshal(raw["action"], &action) != nil || (action != "crop" && action != "rotate" && action != "mirror") {
		return domain.AssetEdit{}, invalidBody()
	}
	var parameters map[string]json.RawMessage
	if json.Unmarshal(raw["parameters"], &parameters) != nil || parameters == nil {
		return domain.AssetEdit{}, invalidBody()
	}
	x, xOK := editInteger(parameters["x"], 0, 9007199254740991)
	y, yOK := editInteger(parameters["y"], 0, 9007199254740991)
	width, wOK := editInteger(parameters["width"], 1, 9007199254740991)
	height, hOK := editInteger(parameters["height"], 1, 9007199254740991)
	angle, aOK := editInteger(parameters["angle"], 0, 270)
	aOK = aOK && (angle == 0 || angle == 90 || angle == 180 || angle == 270)
	var axis string
	axisOK := json.Unmarshal(parameters["axis"], &axis) == nil && (axis == "horizontal" || axis == "vertical")
	var value any
	kind := ""
	// 显式结构保持参数字段为原 action 对象，不将另一 action 的未使用字段写入表。
	if xOK && yOK && wOK && hOK {
		kind = "crop"
		value = map[string]float64{"x": x, "y": y, "width": width, "height": height}
	} else if aOK {
		kind = "rotate"
		value = struct {
			Angle float64 `json:"angle"`
		}{angle}
	} else if axisOK {
		kind = "mirror"
		value = struct {
			Axis string `json:"axis"`
		}{axis}
	}
	if kind != action {
		return domain.AssetEdit{}, invalidBody()
	}
	encoded, e := json.Marshal(value)
	if e != nil {
		return domain.AssetEdit{}, e
	}
	return domain.AssetEdit{Action: action, Parameters: encoded}, nil
}

// assetEditsGet 返回 actor/r 已授权资产的原顺序操作，w 不包含存储路径或内部序号。
func (s *Server) assetEditsGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	edits, e := s.edits.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]any{"assetId": id, "edits": edits})
	return nil
}

// assetEditsReplace 验证 actor/r 的非空操作列表及重复 action，向 w 返回实际编辑 ID，不宣称 worker 已完成。
func (s *Server) assetEditsReplace(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var body struct {
		Edits *[]map[string]json.RawMessage `json:"edits" required:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if body.Edits == nil || len(*body.Edits) == 0 {
		return invalidBody()
	}
	edits := make([]domain.AssetEdit, 0, len(*body.Edits))
	seen := map[string]bool{}
	for _, raw := range *body.Edits {
		edit, e := parseAssetEdit(raw)
		if e != nil {
			return e
		}
		key := edit.Action
		if key == "mirror" {
			key += string(edit.Parameters)
		}
		if seen[key] {
			return invalidBody()
		}
		seen[key] = true
		edits = append(edits, edit)
	}
	rows, e := s.edits.Replace(r.Context(), actor, id, edits)
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]any{"assetId": id, "edits": rows})
	return nil
}

// assetEditsDelete 校验 actor/r 后清空原编辑列表并入队恢复派生图，向 w 返回原无正文 204。
func (s *Server) assetEditsDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.edits.Delete(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) cropVersion(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var body struct {
		Checksum string                       `json:"checksum"`
		Edits    []map[string]json.RawMessage `json:"edits"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if len(body.Edits) < 1 || len(body.Edits) > 4 {
		return invalidBody()
	}
	var edits []domain.AssetEdit
	for _, raw := range body.Edits {
		edit, err := parseAssetEdit(raw)
		if err != nil {
			return err
		}
		edits = append(edits, edit)
	}
	if s.photoEditCommitter == nil || s.photoEditWriter == nil {
		return invalidBody()
	}
	row, e := s.photoEditCommitter.Crop(r.Context(), actor, s.photoEditWriter, id, body.Checksum, edits)
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]string{"id": row.ID})
	return nil
}
