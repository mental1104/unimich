package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strconv"
)

// stackAssetResponse 省略原堆叠查询未加载的 owner/stack，Tags 的 nil 表示创建/搜索未加载而非空数组。
type stackAssetResponse struct {
	assetResponse
	Owner *userResponse       `json:"owner,omitempty"`
	Stack *assetStackResponse `json:"stack,omitempty"`
	Tags  *[]map[string]any   `json:"tags,omitempty"`
}

// stackResponse 是原三个公开字段；成员保持主图优先，其它按数据库拍摄时间顺序。
type stackResponse struct {
	ID        string               `json:"id"`
	PrimaryID string               `json:"primaryAssetId"`
	Assets    []stackAssetResponse `json:"assets"`
}

// stackDTO 将 view 的嵌套 PG JSON 日期原样写出，为 actor 计算收藏；不把详情加载规则套到堆叠成员。
func stackDTO(view domain.StackView, actor domain.Actor) stackResponse {
	result := stackResponse{ID: view.ID, PrimaryID: view.PrimaryID, Assets: []stackAssetResponse{}}
	ordered := make([]domain.StackMember, 0, len(view.Members))
	for _, m := range view.Members {
		if m.Asset.ID == view.PrimaryID {
			ordered = append(ordered, m)
		}
	}
	for _, m := range view.Members {
		if m.Asset.ID != view.PrimaryID {
			ordered = append(ordered, m)
		}
	}
	for _, m := range ordered {
		dto := assetDTO(m.Asset, actor)
		dto.CreatedAt = m.CreatedText
		dto.UpdatedAt = m.UpdatedText
		dto.FileCreatedAt = m.FileCreatedText
		dto.FileModifiedAt = m.FileModifiedText
		dto.LocalDateTime = m.LocalText
		item := stackAssetResponse{assetResponse: dto}
		if view.TagsLoaded {
			tags := make([]map[string]any, 0, len(m.Tags))
			for _, t := range m.Tags {
				tag := tagHTTP(t.Tag)
				tag["createdAt"] = t.CreatedText
				tag["updatedAt"] = t.UpdatedText
				tags = append(tags, tag)
			}
			item.Tags = &tags
		}
		result.Assets = append(result.Assets, item)
	}
	return result
}

// stackRoutes 注册八个原 HTTP 契约入口，不用只有鉴权行为的占位接口。
func (s *Server) stackRoutes(r chi.Router) {
	s.route(r, "GET", "/api/admin/fork/photo-pairs", "asset.read", true, s.previewPhotoPairs)
	s.route(r, "POST", "/api/admin/fork/photo-pairs/{first}/{second}", "stack.create", true, s.confirmPhotoPair)
	s.route(r, "GET", "/api/stacks", "stack.read", false, s.searchStacks)
	s.route(r, "POST", "/api/stacks", "stack.create", false, s.createStack)
	s.route(r, "DELETE", "/api/stacks", "stack.delete", false, s.deleteStacks)
	s.route(r, "GET", "/api/stacks/{id}", "stack.read", false, s.getStack)
	s.route(r, "PUT", "/api/stacks/{id}", "stack.update", false, s.updateStack)
	s.route(r, "PATCH", "/api/stacks/{id}", "stack.update", false, s.updateStack)
	s.route(r, "DELETE", "/api/stacks/{id}", "stack.delete", false, s.deleteStack)
	s.route(r, "DELETE", "/api/stacks/{id}/assets/{assetId}", "stack.update", false, s.removeStackAsset)
}

// stackID 校验 r 的堆叠路径 UUID v4，保留原字符串大小写以便资源权限精确比较。
func stackID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// stackIDsBody 从 r 读取 field 的必填 UUID 列表，minimum 按输入项数校验，不先去重。
func stackIDsBody(r *http.Request, field string, minimum int) ([]string, error) {
	var body map[string]json.RawMessage
	if e := decode(r, &body); e != nil {
		return nil, e
	}
	if e := requiredInput(body, inputRequirement{Name: field, Type: "array"}); e != nil {
		return nil, e
	}
	raw, ok := body[field]
	var ids []string
	if !ok || string(raw) == "null" || json.Unmarshal(raw, &ids) != nil || !albumIDs(ids) || len(ids) < minimum {
		return nil, invalidBody()
	}
	return ids, nil
}

// searchStacks 校验 r 的可选主图过滤，向 w 返回 actor 的堆叠及创建/搜索形状的成员。
func (s *Server) searchStacks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var primary *string
	if values, ok := r.URL.Query()["primaryAssetId"]; ok {
		if len(values) != 1 || !validID(values[0]) {
			return invalidBody()
		}
		primary = &values[0]
	}
	views, e := s.stacks.Search(r.Context(), actor, primary)
	if e != nil {
		return e
	}
	result := make([]stackResponse, 0, len(views))
	for _, view := range views {
		result = append(result, stackDTO(view, actor))
	}
	writeJSON(w, 200, result)
	return nil
}

// createStack 为 actor 将 r 的 assetIds 首项作为主图创建/合并，向 w 返回原 201 响应。
func (s *Server) createStack(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	ids, e := stackIDsBody(r, "assetIds", 2)
	if e != nil {
		return e
	}
	view, e := s.stacks.Create(r.Context(), actor, ids)
	if e != nil {
		return e
	}
	writeJSON(w, 201, stackDTO(view, actor))
	return nil
}

// getStack 按 r 的 id 读取 actor 拥有的组，向 w 返回含 tags 的详情。
func (s *Server) getStack(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := stackID(r)
	if e != nil {
		return e
	}
	view, e := s.stacks.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, stackDTO(view, actor))
	return nil
}

// updateStack 验证 r 的可选 primaryAssetId，为 actor 切换主图，向 w 返回更新后详情；null 不作为省略。
func (s *Server) updateStack(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := stackID(r)
	if e != nil {
		return e
	}
	var body map[string]json.RawMessage
	if e = decode(r, &body); e != nil {
		return e
	}
	if body == nil {
		return invalidBody()
	}
	var primary *string
	if raw, ok := body["primaryAssetId"]; ok {
		var value string
		if json.Unmarshal(raw, &value) != nil || !validID(value) {
			return invalidBody()
		}
		primary = &value
	}
	view, e := s.stacks.Update(r.Context(), actor, id, primary)
	if e != nil {
		return e
	}
	writeJSON(w, 200, stackDTO(view, actor))
	return nil
}

// deleteStack 按 r 的 id 解散 actor 的单组，向 w 返回 204，原资源不删除。
func (s *Server) deleteStack(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := stackID(r)
	if e != nil {
		return e
	}
	if e = s.stacks.Delete(r.Context(), actor, []string{id}); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// deleteStacks 验证 r 的 ids 全批权限后解散 actor 的组，向 w 返回 204；空批保留原失败。
func (s *Server) deleteStacks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	ids, e := stackIDsBody(r, "ids", 0)
	if e != nil {
		return e
	}
	if e = s.stacks.Delete(r.Context(), actor, ids); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// removeStackAsset 校验 r 的两个 UUID，为 actor 从组内移除非主图，向 w 返回 204。
func (s *Server) removeStackAsset(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := stackID(r)
	if e != nil {
		return e
	}
	asset := chi.URLParam(r, "assetId")
	if !validID(asset) {
		return invalidBody()
	}
	if e = s.stacks.Remove(r.Context(), actor, id, asset); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// 预览需要管理员和资产读取权限。限制并行的全库读取，请求完成即释放。
var photoPreviewSlot = make(chan struct{}, 1)

func (s *Server) previewPhotoPairs(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 {
			return &domain.Fault{Kind: domain.Invalid, Message: "Invalid offset"}
		}
		offset = n
	}
	select {
	case photoPreviewSlot <- struct{}{}:
		defer func() { <-photoPreviewSlot }()
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		return nil
	}
	p, e := s.stacks.PreviewPhotoPairs(r.Context(), actor, offset)
	if e != nil {
		return e
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, p)
	return nil
}
func (s *Server) confirmPhotoPair(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	first, second := chi.URLParam(r, "first"), chi.URLParam(r, "second")
	if !validID(first) || !validID(second) || first == second {
		return &domain.Fault{Kind: domain.Invalid, Message: "Invalid photo pair"}
	}
	if e := s.stacks.ConfirmPhotoPair(r.Context(), actor, first, second); e != nil {
		return e
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
