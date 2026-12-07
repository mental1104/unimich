package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
	"time"
)

// memoryResponse 保留原可选日期的省略和裸资产形状，不加载隐私关联。
type memoryResponse struct {
	ID        string               `json:"id"`
	OwnerID   string               `json:"ownerId"`
	Type      string               `json:"type"`
	Data      domain.MemoryData    `json:"data"`
	Saved     bool                 `json:"isSaved"`
	CreatedAt string               `json:"createdAt"`
	UpdatedAt string               `json:"updatedAt"`
	MemoryAt  string               `json:"memoryAt"`
	DeletedAt *string              `json:"deletedAt,omitempty"`
	SeenAt    *string              `json:"seenAt,omitempty"`
	ShowAt    *string              `json:"showAt,omitempty"`
	HideAt    *string              `json:"hideAt,omitempty"`
	Assets    []stackAssetResponse `json:"assets"`
}

// memoryDTO 将 value 映射为 actor 的原回忆 DTO，裸成员使用 PG JSON 日期并省略未加载关联。
func memoryDTO(value domain.Memory, actor domain.Actor) memoryResponse {
	result := memoryResponse{ID: value.ID, OwnerID: value.OwnerID, Type: value.Type, Data: value.Data, Saved: value.Saved, CreatedAt: dateTime(value.CreatedAt), UpdatedAt: dateTime(value.UpdatedAt), MemoryAt: dateTime(value.MemoryAt), DeletedAt: nullableDate(value.DeletedAt), SeenAt: nullableDate(value.SeenAt), ShowAt: nullableDate(value.ShowAt), HideAt: nullableDate(value.HideAt), Assets: []stackAssetResponse{}}
	for _, m := range value.Assets {
		dto := assetDTO(m.Asset, actor)
		dto.CreatedAt = m.CreatedText
		dto.UpdatedAt = m.UpdatedText
		dto.FileCreatedAt = m.FileCreatedText
		dto.FileModifiedAt = m.FileModifiedText
		dto.LocalDateTime = m.LocalText
		result.Assets = append(result.Assets, stackAssetResponse{assetResponse: dto})
	}
	return result
}

// memoryRoutes 注册九个真实 HTTP 入口，后台自动生成任务仍留在原 worker。
func (s *Server) memoryRoutes(r chi.Router) {
	s.route(r, "GET", "/api/memories", "memory.read", false, s.memoryList)
	s.route(r, "POST", "/api/memories", "memory.create", false, s.memoryCreate)
	s.route(r, "GET", "/api/memories/statistics", "memory.statistics", false, s.memoryStats)
	s.route(r, "GET", "/api/memories/{id}", "memory.read", false, s.memoryGet)
	s.route(r, "PUT", "/api/memories/{id}", "memory.update", false, s.memoryUpdate)
	s.route(r, "PATCH", "/api/memories/{id}", "memory.update", false, s.memoryUpdate)
	s.route(r, "DELETE", "/api/memories/{id}", "memory.delete", false, s.memoryDelete)
	s.route(r, "PUT", "/api/memories/{id}/assets", "memoryAsset.create", false, s.memoryAssetsAdd)
	s.route(r, "DELETE", "/api/memories/{id}/assets", "memoryAsset.delete", false, s.memoryAssetsRemove)
}

// memoryKind 判断 value 是否为原两种回忆类型，不扩展任意用户类型。
func memoryKind(value string) bool { return value == "on_this_day" || value == "birthday" }

// memoryDate 把可选 text 解为原 JS Date 毫秒精度 UTC；nil 表示缺失，错误不会传入数据库。
func memoryDate(text *string) (*time.Time, error) {
	if text == nil {
		return nil, nil
	}
	value, e := time.Parse(time.RFC3339Nano, *text)
	if e != nil {
		value, e = time.Parse("2006-01-02T15:04Z07:00", *text)
	}
	if e != nil {
		return nil, invalidBody()
	}
	value = value.UTC().Truncate(time.Millisecond)
	return &value, nil
}

// memoryQuery 校验 r 的原查询参数，重复已知参数拒绝；统计复用同一 DTO 但应用层忽略分页/id。
func memoryQuery(r *http.Request) (domain.MemoryQuery, error) {
	q := r.URL.Query()
	result := domain.MemoryQuery{}
	for _, name := range []string{"id", "type", "for", "isSaved", "isUpcoming", "isTrashed", "size", "page", "order"} {
		v, ok := q[name]
		if !ok {
			continue
		}
		if len(v) != 1 {
			return result, invalidBody()
		}
		value := v[0]
		switch name {
		case "id":
			if !validID(value) {
				return result, invalidBody()
			}
			result.ID = &value
		case "type":
			if !memoryKind(value) {
				return result, invalidBody()
			}
			result.Type = &value
		case "for":
			date, e := time.Parse("2006-01-02", value)
			if e != nil {
				return result, invalidBody()
			}
			result.For = &date
		case "isSaved", "isUpcoming", "isTrashed":
			if value != "true" && value != "false" {
				return result, invalidBody()
			}
			flag := value == "true"
			switch name {
			case "isSaved":
				result.Saved = &flag
			case "isUpcoming":
				result.Upcoming = &flag
			case "isTrashed":
				result.Trashed = flag
			}
		case "size", "page":
			n, e := hlsNumber(value, true, name)
			if e != nil || n < 1 {
				return result, invalidBody()
			}
			integer := int64(n)
			if name == "size" {
				result.Size = &integer
			} else {
				result.Page = &integer
			}
		case "order":
			if value != "asc" && value != "desc" && value != "random" {
				return result, invalidBody()
			}
			result.Order = value
		}
	}
	return result, nil
}

// memoryList 向 w 返回 actor/r 筛选后的非空回忆列表，保留空数组而非 null。
func (s *Server) memoryList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q, e := memoryQuery(r)
	if e != nil {
		return e
	}
	rows, e := s.memories.List(r.Context(), actor, q)
	if e != nil {
		return e
	}
	result := make([]memoryResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, memoryDTO(row, actor))
	}
	writeJSON(w, 200, result)
	return nil
}

// memoryStats 向 w 返回 actor/r 的原记录统计，空成员仍计入 total。
func (s *Server) memoryStats(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q, e := memoryQuery(r)
	if e != nil {
		return e
	}
	count, e := s.memories.Statistics(r.Context(), actor, q)
	if e != nil {
		return e
	}
	writeJSON(w, 200, struct {
		Total int64 `json:"total"`
	}{count})
	return nil
}

// memoryGet 校验 actor/r 的 UUID，向 w 返回已鉴权详情。
func (s *Server) memoryGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	value, e := s.memories.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, memoryDTO(value, actor))
	return nil
}

// memoryCreate 严格解码 actor/r 的回忆类型、数据和可选日期，向 w 返回真实事务创建结果。
func (s *Server) memoryCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Type *string `json:"type" required:"true" enum:"on_this_day|birthday"`
		Data *struct {
			Year       *int    `json:"year"`
			PersonID   *string `json:"personId"`
			PersonName *string `json:"personName"`
		} `json:"data" required:"true"`
		MemoryAt *string  `json:"memoryAt" required:"true" expectedLabel:"ISO 8601 datetime string"`
		SeenAt   *string  `json:"seenAt"`
		ShowAt   *string  `json:"showAt"`
		HideAt   *string  `json:"hideAt"`
		Saved    *bool    `json:"isSaved"`
		AssetIDs []string `json:"assetIds"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Type == nil || !memoryKind(*body.Type) || body.Data == nil || body.Data.Year == nil || *body.Data.Year < 1000 || *body.Data.Year > 9999 || body.MemoryAt == nil {
		return invalidBody()
	}
	if body.Data.PersonID != nil && !validID(*body.Data.PersonID) {
		return invalidBody()
	}
	if *body.Type == "birthday" && (body.Data.PersonID == nil || body.Data.PersonName == nil) {
		return invalidBody()
	}
	for _, id := range body.AssetIDs {
		if !validID(id) {
			return invalidBody()
		}
	}
	date, e := memoryDate(body.MemoryAt)
	if e != nil {
		return e
	}
	seen, e := memoryDate(body.SeenAt)
	if e != nil {
		return e
	}
	show, e := memoryDate(body.ShowAt)
	if e != nil {
		return e
	}
	hide, e := memoryDate(body.HideAt)
	if e != nil {
		return e
	}
	saved := body.Saved != nil && *body.Saved
	value, e := s.memories.Create(r.Context(), actor, domain.MemoryCreate{Type: *body.Type, Data: domain.MemoryData{Year: *body.Data.Year, PersonID: body.Data.PersonID, PersonName: body.Data.PersonName}, MemoryAt: *date, SeenAt: seen, ShowAt: show, HideAt: hide, Saved: saved, AssetIDs: body.AssetIDs})
	if e != nil {
		return e
	}
	writeJSON(w, 201, memoryDTO(value, actor))
	return nil
}

// memoryUpdate 校验 actor/r 的非空补丁，向 w 返回保存后 DTO；未知字段不构成有效修改。
func (s *Server) memoryUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	var body struct {
		Saved    *bool   `json:"isSaved"`
		MemoryAt *string `json:"memoryAt"`
		SeenAt   *string `json:"seenAt"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Saved == nil && body.MemoryAt == nil && body.SeenAt == nil {
		return hlsValidation([]domain.ValidationIssue{{Code: "custom", JSONPath: []any{}, Message: "At least one of the following fields is required: isSaved, seenAt, memoryAt"}})
	}
	date, e := memoryDate(body.MemoryAt)
	if e != nil {
		return e
	}
	seen, e := memoryDate(body.SeenAt)
	if e != nil {
		return e
	}
	value, e := s.memories.Update(r.Context(), actor, id, domain.MemoryPatch{Saved: body.Saved, MemoryAt: date, SeenAt: seen})
	if e != nil {
		return e
	}
	writeJSON(w, 200, memoryDTO(value, actor))
	return nil
}

// memoryDelete 校验 actor/r 的 id 并向 w 返回 204，资产原片保持不动。
func (s *Server) memoryDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	if e := s.memories.Remove(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// memoryAssets 将 actor/r 的 ids 按 add 规则变更，向 w 输出逐项结果。
func (s *Server) memoryAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor, add bool) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	ids, e := stackIDsBody(r, "ids", 0)
	if e != nil {
		return e
	}
	result, e := s.memories.Assets(r.Context(), actor, id, ids, add)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// memoryAssetsAdd 将 actor/r 的增加请求交给共同处理器，w 接收逐项结果。
func (s *Server) memoryAssetsAdd(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.memoryAssets(w, r, actor, true)
}

// memoryAssetsRemove 将 actor/r 的移除请求交给共同处理器，w 接收逐项结果。
func (s *Server) memoryAssetsRemove(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.memoryAssets(w, r, actor, false)
}
