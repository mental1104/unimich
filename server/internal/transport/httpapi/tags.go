package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"regexp"
	"strings"
)

// tagColorPattern 沿用原 DTO 的 3/4/6/8 位十六进制，不强制小写或扩展短色值。
var tagColorPattern = regexp.MustCompile(`^#?([0-9A-Fa-f]{3}|[0-9A-Fa-f]{4}|[0-9A-Fa-f]{6}|[0-9A-Fa-f]{8})$`)

// tagRoutes 注册原十个契约入口，API Key scope 与资源所有权分别检查。
func (s *Server) tagRoutes(r chi.Router) {
	s.enrichmentRoutes(r)
	s.route(r, "POST", "/api/fork/tags/discover", "tag.read", false, s.discoverTags)
	s.route(r, "GET", "/api/fork/tags/usage", "tag.read", false, s.tagUsage)
	s.route(r, "POST", "/api/tags", "tag.create", false, s.createTag)
	s.route(r, "GET", "/api/tags", "tag.read", false, s.listTags)
	s.route(r, "PUT", "/api/tags", "tag.create", false, s.upsertTags)
	s.route(r, "PUT", "/api/tags/assets", "tag.asset", false, s.bulkTagAssets)
	s.route(r, "GET", "/api/tags/{id}", "tag.read", false, s.getTag)
	s.route(r, "PUT", "/api/tags/{id}", "tag.update", false, s.updateTag)
	s.route(r, "PATCH", "/api/tags/{id}", "tag.update", false, s.updateTag)
	s.route(r, "DELETE", "/api/tags/{id}", "tag.delete", false, s.deleteTag)
	s.route(r, "PUT", "/api/tags/{id}/assets", "tag.asset", false, s.changeTagAssets)
	s.route(r, "DELETE", "/api/tags/{id}/assets", "tag.asset", false, s.changeTagAssets)
}

// tagHTTP 将 tag 转为原协议，根 parentId 和无 color 时省略，不返回 null 或所属用户。
func tagHTTP(tag domain.Tag) map[string]any {
	parts := strings.Split(tag.Value, "/")
	result := map[string]any{"id": tag.ID, "name": parts[len(parts)-1], "value": tag.Value, "createdAt": dateTime(tag.CreatedAt), "updatedAt": dateTime(tag.UpdatedAt)}
	if tag.ParentID != nil {
		result["parentId"] = *tag.ParentID
	}
	if tag.Color != nil {
		result["color"] = *tag.Color
	}
	return result
}

// tagPatch 解析 r 的原 create/update DTO，create 决定 name 必填和 parentId 验证；返回 patch、可空父 ID 或 400。
func tagPatch(r *http.Request, create bool) (domain.TagPatch, *string, error) {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return domain.TagPatch{}, nil, e
	}
	if create {
		if e := requiredInput(raw, inputRequirement{Name: "name", Type: "string"}); e != nil {
			return domain.TagPatch{}, nil, e
		}
	}
	if raw == nil {
		return domain.TagPatch{}, nil, invalidBody()
	}
	patch := domain.TagPatch{}
	var parent *string
	for field, value := range raw {
		switch field {
		case "name":
			var text string
			if string(value) == "null" || json.Unmarshal(value, &text) != nil || strings.Contains(text, "/") {
				return patch, nil, invalidBody()
			}
			patch.Name = &text
		case "color":
			patch.SetColor = true
			if string(value) == "null" {
				continue
			}
			var text string
			if json.Unmarshal(value, &text) != nil || !tagColorPattern.MatchString(text) {
				return patch, nil, invalidBody()
			}
			if !strings.HasPrefix(text, "#") {
				text = "#" + text
			}
			patch.Color = &text
		case "parentId":
			if !create || string(value) == "null" {
				continue
			}
			var id string
			if json.Unmarshal(value, &id) != nil || !validID(id) {
				return patch, nil, invalidBody()
			}
			parent = &id
		}
	}
	if create && patch.Name == nil {
		return patch, nil, invalidBody()
	}
	return patch, parent, nil
}

// tagID 校验 r 的 UUID v4 路径，不接受空 id 或其它 UUID 版本。
func tagID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// createTag 为 actor 创建 r 的标签，向 w 返回原 201 DTO。
func (s *Server) createTag(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	patch, parent, e := tagPatch(r, true)
	if e != nil {
		return e
	}
	tag, e := s.tags.Create(r.Context(), actor, *patch.Name, parent, patch.Color)
	if e != nil {
		return e
	}
	writeJSON(w, 201, tagHTTP(tag))
	return nil
}

// listTags 向 w 返回 actor 本人的 r 上下文查询结果，空列表保持 []。
func (s *Server) listTags(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	tags, e := s.tags.List(r.Context(), actor)
	if e != nil {
		return e
	}
	result := make([]map[string]any, 0, len(tags))
	for _, tag := range tags {
		result = append(result, tagHTTP(tag))
	}
	writeJSON(w, 200, result)
	return nil
}

// getTag 校验 r 的 id 并为 actor 读取标签，向 w 返回原 DTO。
func (s *Server) getTag(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	tag, e := s.tags.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, tagHTTP(tag))
	return nil
}

// updateTag 解析 r 的可选字段，为 actor 修改标签并向 w 返回更新 DTO。
func (s *Server) updateTag(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	patch, _, e := tagPatch(r, false)
	if e != nil {
		return e
	}
	tag, e := s.tags.Update(r.Context(), actor, id, patch)
	if e != nil {
		return e
	}
	writeJSON(w, 200, tagHTTP(tag))
	return nil
}

// deleteTag 为 actor 删除 r 的 id，向 w 返回原 204 无正文。
func (s *Server) deleteTag(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.tags.Delete(r.Context(), actor, id); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// upsertTags 校验 r 的必填字符串列表，为 actor 顺序创建层级，向 w 只返回每个输入的最终叶标签。
func (s *Server) upsertTags(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if e := requiredInput(raw, inputRequirement{Name: "tags", Type: "array"}); e != nil {
		return e
	}
	value, ok := raw["tags"]
	var names []string
	if !ok || string(value) == "null" || json.Unmarshal(value, &names) != nil {
		return invalidBody()
	}
	var entries []json.RawMessage
	if json.Unmarshal(value, &entries) != nil {
		return invalidBody()
	}
	for _, entry := range entries {
		if string(entry) == "null" {
			return invalidBody()
		}
	}
	tags, e := s.tags.Upsert(r.Context(), actor, names)
	if e != nil {
		return e
	}
	result := make([]map[string]any, 0, len(tags))
	for _, tag := range tags {
		result = append(result, tagHTTP(tag))
	}
	writeJSON(w, 200, result)
	return nil
}

// tagIDsBody 解析 raw 的 field 精确 UUID 数组；字段缺失/null/非 UUID 均返回 400，不去重。
func tagIDsBody(raw map[string]json.RawMessage, field string) ([]string, error) {
	if e := requiredInput(raw, inputRequirement{Name: field, Type: "array"}); e != nil {
		return nil, e
	}
	value, ok := raw[field]
	var ids []string
	if !ok || string(value) == "null" || json.Unmarshal(value, &ids) != nil || !albumIDs(ids) {
		return nil, invalidBody()
	}
	return ids, nil
}

// changeTagAssets 解析 r 的 ids，向 w 返回 actor 逐项成功或原错误原因，重复项不计成功。
func (s *Server) changeTagAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var raw map[string]json.RawMessage
	if e = decode(r, &raw); e != nil {
		return e
	}
	ids, e := tagIDsBody(raw, "ids")
	if e != nil {
		return e
	}
	result, e := s.tags.Assets(r.Context(), actor, id, ids, r.Method == "DELETE")
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// bulkTagAssets 在 actor 资源权限内处理 r 的两组 ID，向 w 返回实际新增关系数，忽略无权限项。
func (s *Server) bulkTagAssets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if e := requiredInput(raw, inputRequirement{Name: "tagIds", Type: "array"}, inputRequirement{Name: "assetIds", Type: "array"}); e != nil {
		return e
	}
	tags, e := tagIDsBody(raw, "tagIds")
	if e != nil {
		return e
	}
	assets, e := tagIDsBody(raw, "assetIds")
	if e != nil {
		return e
	}
	count, e := s.tags.BulkAssets(r.Context(), actor, tags, assets)
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]int{"count": count})
	return nil
}

func (s *Server) tagUsage(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	for _, permission := range []string{"asset.read", "asset.statistics"} {
		if err := s.identity.Authorize(actor, permission, false); err != nil {
			return err
		}
	}
	usage, err := s.tags.Usage(r.Context(), actor)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, usage)
	return nil
}

func (s *Server) discoverTags(w http.ResponseWriter, r *http.Request, a domain.Actor) error {
	for _, permission := range []string{"asset.read", "asset.view", "asset.statistics", "userPreference.read"} {
		if e := s.identity.Authorize(a, permission, false); e != nil {
			return e
		}
	}
	result, e := s.tags.Discover(r.Context(), a)
	if e != nil {
		return e
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, result)
	return nil
}
