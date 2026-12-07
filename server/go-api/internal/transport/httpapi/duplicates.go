package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"net/http"
	"reflect"
)

// duplicateResponse 保留原组 ID、完整裸资产/EXIF/标签及建议保留 ID。
type duplicateResponse struct {
	ID        string               `json:"duplicateId"`
	Assets    []stackAssetResponse `json:"assets"`
	Suggested []string             `json:"suggestedKeepAssetIds"`
}

// duplicateExifCount 按原 JS Object.values(...).filter(Boolean) 统计 value 的公开 EXIF 值，0/空/null/NaN 不计。
func duplicateExifCount(value *exifResponse) int {
	if value == nil {
		return 0
	}
	v := reflect.ValueOf(value).Elem()
	count := 0
	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		if field.Kind() == reflect.Pointer {
			if field.IsNil() {
				continue
			}
			field = field.Elem()
		}
		truth := true
		switch field.Kind() {
		case reflect.String:
			truth = field.Len() > 0
		case reflect.Bool:
			truth = field.Bool()
		case reflect.Int, reflect.Int32, reflect.Int64:
			truth = field.Int() != 0
		case reflect.Float32, reflect.Float64:
			truth = field.Float() != 0 && !math.IsNaN(field.Float())
		}
		if truth {
			count++
		}
	}
	return count
}

// duplicateDTO 将 group 映射为 actor 的原响应，文件最大/EXIF 最丰富优先，同分选原成员顺序最后一项。
func duplicateDTO(group domain.DuplicateGroup, actor domain.Actor) duplicateResponse {
	result := duplicateResponse{ID: group.ID, Assets: []stackAssetResponse{}, Suggested: []string{}}
	best := -1
	var bestSize int64
	bestExif := -1
	for _, member := range group.Members {
		dto := assetDTO(member.Asset, actor)
		dto.CreatedAt = member.CreatedText
		dto.UpdatedAt = member.UpdatedText
		dto.FileCreatedAt = member.FileCreatedText
		dto.FileModifiedAt = member.FileModifiedText
		dto.LocalDateTime = member.LocalText
		tags := []map[string]any{}
		for _, t := range member.Tags {
			value := tagHTTP(t.Tag)
			value["createdAt"] = t.CreatedText
			value["updatedAt"] = t.UpdatedText
			tags = append(tags, value)
		}
		result.Assets = append(result.Assets, stackAssetResponse{assetResponse: dto, Tags: &tags})
		var size int64
		if dto.EXIF != nil && dto.EXIF.Size != nil {
			size = *dto.EXIF.Size
		}
		count := duplicateExifCount(dto.EXIF)
		if best < 0 || size > bestSize || (size == bestSize && count >= bestExif) {
			best = len(result.Assets) - 1
			bestSize = size
			bestExif = count
		}
	}
	if best >= 0 {
		result.Suggested = append(result.Suggested, result.Assets[best].ID)
	}
	return result
}

// duplicateRoutes 注册原查询、解除和逐组处置入口；每个入口保留原权限 scope。
func (s *Server) duplicateRoutes(r chi.Router) {
	s.route(r, "GET", "/api/duplicates", "duplicate.read", false, s.duplicateList)
	s.route(r, "DELETE", "/api/duplicates", "duplicate.delete", false, s.duplicateDismissAll)
	s.route(r, "DELETE", "/api/duplicates/{id}", "duplicate.delete", false, s.duplicateDismiss)
	s.route(r, "POST", "/api/duplicates/resolve", "duplicate.delete", false, s.duplicateResolve)
}

// duplicateResolve 验证 r 的非空组列表及必填 UUID 数组，再为 actor 执行处置并向 w 返回逐组结果。
func (s *Server) duplicateResolve(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Groups []domain.DuplicateResolution `json:"groups" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if len(body.Groups) == 0 {
		return invalidBody()
	}
	for _, g := range body.Groups {
		if !validID(g.ID) || g.Keep == nil || g.Trash == nil || !albumIDs(g.Keep) || !albumIDs(g.Trash) {
			return invalidBody()
		}
	}
	result, e := s.duplicates.Resolve(r.Context(), actor, body.Groups)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// duplicateList 向 w 返回 actor/r 的实际多成员组及建议，不包含其他用户的组。
func (s *Server) duplicateList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.duplicates.List(r.Context(), actor)
	if e != nil {
		return e
	}
	result := make([]duplicateResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, duplicateDTO(row, actor))
	}
	writeJSON(w, 200, result)
	return nil
}

// duplicateDismiss 校验 actor/r 的组 UUID 并解除关联，向 w 返回 204，照片不会删除。
func (s *Server) duplicateDismiss(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	if e := s.duplicates.Dismiss(r.Context(), actor, []string{id}); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// duplicateDismissAll 按 actor/r 的原可空列表一次检查权限，再解除组关联并向 w 返回 204。
func (s *Server) duplicateDismissAll(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	ids, e := stackIDsBody(r, "ids", 0)
	if e != nil {
		return e
	}
	if e = s.duplicates.Dismiss(r.Context(), actor, ids); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
