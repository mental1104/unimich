package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"net/http"
)

// assetUpdateRoutes 注册原单项和批量 PUT/PATCH，权限始终为 asset.update，不能用相簿 editor 代替 owner。
func (s *Server) assetUpdateRoutes(router chi.Router) {
	for _, method := range []string{"PUT", "PATCH"} {
		s.route(router, method, "/api/assets/{id}", "asset.update", false, s.updateAsset)
		s.route(router, method, "/api/assets", "asset.update", false, s.updateAssets)
	}
}

// parseAssetUpdate 将 r 的精确字段映射为原 single/bulk DTO；日期原样传到数据库，未知字段按源忽略。
func parseAssetUpdate(r *http.Request, bulk bool) (domain.AssetUpdate, error) {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return domain.AssetUpdate{}, e
	}
	if bulk {
		if e := requiredInput(raw, inputRequirement{Name: "ids", Type: "array"}); e != nil {
			return domain.AssetUpdate{}, e
		}
	}
	if raw == nil {
		return domain.AssetUpdate{}, invalidBody()
	}
	result := domain.AssetUpdate{}
	for field, value := range raw {
		null := string(value) == "null"
		switch field {
		case "ids":
			if !bulk {
				continue
			}
			if null || json.Unmarshal(value, &result.IDs) != nil || !albumIDs(result.IDs) {
				return result, invalidBody()
			}
		case "isFavorite":
			var flag bool
			if null || json.Unmarshal(value, &flag) != nil {
				return result, invalidBody()
			}
			result.Fields.Favorite = &flag
		case "visibility":
			var text string
			if null || json.Unmarshal(value, &text) != nil || !oneOf(text, "timeline", "archive", "hidden", "locked") {
				return result, invalidBody()
			}
			result.Fields.Visibility = &text
		case "description", "dateTimeOriginal":
			var text string
			if null || json.Unmarshal(value, &text) != nil {
				return result, invalidBody()
			}
			if field == "description" {
				result.EXIF.Description = &text
			} else {
				result.EXIF.Date = &text
			}
		case "latitude", "longitude":
			var number float64
			if null || json.Unmarshal(value, &number) != nil || math.IsInf(number, 0) || math.IsNaN(number) {
				return result, invalidBody()
			}
			limit := 90.0
			if field == "longitude" {
				limit = 180
			}
			if number < -limit || number > limit {
				return result, invalidBody()
			}
			if field == "latitude" {
				result.EXIF.Latitude = &number
			} else {
				result.EXIF.Longitude = &number
			}
		case "rating":
			result.EXIF.RatingSet = true
			if null {
				continue
			}
			var number float64
			if json.Unmarshal(value, &number) != nil || math.Trunc(number) != number || number < -1 || number > 5 || number == 0 {
				return result, invalidBody()
			}
			rating := int32(number)
			result.EXIF.Rating = &rating
		case "livePhotoVideoId":
			if bulk {
				continue
			}
			result.Fields.SetMotion = true
			if null {
				continue
			}
			var id string
			if json.Unmarshal(value, &id) != nil || !validID(id) {
				return result, invalidBody()
			}
			result.Fields.MotionID = &id
		case "duplicateId":
			if !bulk {
				continue
			}
			result.Fields.SetDuplicate = true
			if null {
				continue
			}
			var id string
			if json.Unmarshal(value, &id) != nil {
				return result, invalidBody()
			}
			result.Fields.DuplicateID = &id
		case "dateTimeRelative":
			if !bulk {
				continue
			}
			var number float64
			if null || json.Unmarshal(value, &number) != nil || math.Trunc(number) != number || math.Abs(number) > 9007199254740991 {
				return result, invalidBody()
			}
			relative := int64(number)
			result.Relative = &relative
		case "timeZone":
			if !bulk {
				continue
			}
			var zone string
			if null || json.Unmarshal(value, &zone) != nil {
				return result, invalidBody()
			}
			result.Zone = &zone
		}
	}
	if (result.EXIF.Latitude == nil) != (result.EXIF.Longitude == nil) {
		return result, invalidBody()
	}
	if bulk && (result.IDs == nil || result.Relative != nil && result.EXIF.Date != nil) {
		return result, invalidBody()
	}
	return result, nil
}

// updateAsset 校验 r 的 id/正文后为 actor 更新，向 w 返回原完整详情，包括最终读取权限的失败语义。
func (s *Server) updateAsset(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	update, e := parseAssetUpdate(r, false)
	if e != nil {
		return e
	}
	result, e := s.assetUpdate.Single(r.Context(), actor, id, update)
	if e != nil {
		return e
	}
	writeJSON(w, 200, assetDTO(result, actor))
	return nil
}

// updateAssets 校验 r 的批量正文，为 actor 更新全部 ids；w 成功无正文，未知/混合权限在写入前拒绝。
func (s *Server) updateAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	update, e := parseAssetUpdate(r, true)
	if e != nil {
		return e
	}
	if e = s.assetUpdate.Bulk(r.Context(), actor, update); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}
