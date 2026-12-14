package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strings"
)

// albumCategoryRoutes 注册个人目录入口；共享成员可维护自己的目录，不修改相簿实体。
func (s *Server) albumCategoryRoutes(r chi.Router) {
	p := "/api/fork/album-categories"
	s.route(r, "GET", p, "album.read", false, s.categoryState)
	s.route(r, "POST", p, "album.create", false, s.categoryCreate)
	s.route(r, "PUT", p+"/timeline-exclusion", "album.update", false, s.categoryExclusion)
	s.route(r, "PUT", p+"/heading", "album.update", false, s.categoryHeading)
	s.route(r, "PUT", p+"/heading-order", "album.update", false, s.categoryHeadingOrder)
	s.route(r, "PUT", p+"/group", "album.update", false, s.categoryAssign)
	s.route(r, "PATCH", p+"/{id}", "album.update", false, s.categoryRename)
	s.route(r, "DELETE", p+"/{id}", "album.delete", false, s.categoryDelete)
}

// categoryState 向 w 返回 actor/r 的原个人大组与可见组映射。
func (s *Server) categoryState(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	state, e := s.categories.State(r.Context(), actor)
	if e != nil {
		return e
	}
	writeJSON(w, 200, state)
	return nil
}

// categoryName 解码 r 的名称并按原 JS trim/UTF-16 长度验证，未知顶层字段按源忽略。
func categoryName(r *http.Request) (string, error) {
	var object map[string]json.RawMessage
	if e := decode(r, &object); e != nil {
		return "", e
	}
	if e := requiredInput(object, inputRequirement{Name: "name", Type: "string"}); e != nil {
		return "", e
	}
	return presetText(object["name"], 1, 100, true)
}

// categoryCreate 为 actor/r 创建个人大组，向 w 返回 201，虚拟默认名称由应用检查。
func (s *Server) categoryCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	name, e := categoryName(r)
	if e != nil {
		return e
	}
	value, e := s.categories.Save(r.Context(), actor, "", name)
	if e != nil {
		return e
	}
	writeJSON(w, 201, value)
	return nil
}

// categoryRename 验证 actor/r 的 v4 路径与名称，向 w 返回 200 或原 404/409。
func (s *Server) categoryRename(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	name, e := categoryName(r)
	if e != nil {
		return e
	}
	value, e := s.categories.Save(r.Context(), actor, id, name)
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// categoryDelete 删除 actor/r 的自有分类，向 w 返回 204，不改相簿名称、资产和成员。
func (s *Server) categoryDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	if e := s.categories.Delete(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// categoryAssign 验证 actor/r 的可空通用 UUID 与必填组名；空组名合法，未知顶层字段忽略。
func (s *Server) categoryAssign(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var object map[string]json.RawMessage
	if e := decode(r, &object); e != nil {
		return e
	}
	if e := requiredInput(object, inputRequirement{Name: "groupName", Type: "string"}, inputRequirement{Name: "categoryId", Type: "string", Nullable: true}); e != nil {
		return e
	}
	group, e := presetText(object["groupName"], 0, int(^uint(0)>>1), true)
	if e != nil {
		return e
	}
	category, e := presetUUID(object["categoryId"], true)
	if e != nil {
		return e
	}
	var label *string
	if raw, ok := object["displayName"]; ok {
		text, err := presetText(raw, 1, 100, true)
		if err != nil || group == "" {
			return invalidBody()
		}
		label = &text
	}
	if e = s.categories.Assign(r.Context(), actor, group, category, label); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) categoryExclusion(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var input struct {
		Key     string `json:"key"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decode(r, &input); err != nil {
		return err
	}
	if actor.SharedLink != nil || input.Enabled == nil || !collectionID.MatchString(strings.TrimPrefix(input.Key, "smart:")) {
		return invalidBody()
	}
	if err := s.categories.SetTimelineExclusion(r.Context(), actor, strings.ToLower(input.Key), *input.Enabled); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// 标题必须显式传入，避免漏字段时意外清除已有标题。
func (s *Server) categoryHeading(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var input struct {
		Group   json.RawMessage `json:"groupName"`
		Keys    []string        `json:"keys"`
		Heading json.RawMessage `json:"heading"`
	}
	if err := decode(r, &input); err != nil {
		return err
	}
	group, err := presetText(input.Group, 1, int(^uint(0)>>1), true)
	if err != nil || strings.ContainsRune(group, 0) || actor.SharedLink != nil || len(input.Keys) == 0 || len(input.Keys) > 1000 {
		return invalidBody()
	}
	heading, err := presetText(input.Heading, 0, 60, true)
	if err != nil || strings.ContainsAny(heading, "\x00\r\n") {
		return invalidBody()
	}
	seen := make(map[string]bool, len(input.Keys))
	for i, k := range input.Keys {
		if !collectionID.MatchString(strings.TrimPrefix(k, "smart:")) {
			return invalidBody()
		}
		key := strings.ToLower(k)
		if seen[key] {
			return invalidBody()
		}
		seen[key] = true
		input.Keys[i] = key
	}
	if err = s.categories.SetAlbumHeading(r.Context(), actor, group, input.Keys, heading); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// 小标题在各存储分组内按完整文本标识，不接受未标注区或重复标题。
func (s *Server) categoryHeadingOrder(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var input struct {
		Group    json.RawMessage   `json:"groupName"`
		Headings []json.RawMessage `json:"headings"`
	}
	if err := decode(r, &input); err != nil {
		return err
	}
	group, err := presetText(input.Group, 1, int(^uint(0)>>1), true)
	if err != nil || strings.ContainsRune(group, 0) || actor.SharedLink != nil || len(input.Headings) < 2 || len(input.Headings) > 1000 {
		return invalidBody()
	}
	order := make([]string, len(input.Headings))
	seen := make(map[string]bool, len(order))
	for i, raw := range input.Headings {
		heading, e := presetText(raw, 1, 60, true)
		if e != nil || strings.ContainsAny(heading, "\x00\r\n") || seen[heading] {
			return invalidBody()
		}
		seen[heading] = true
		order[i] = heading
	}
	if err = s.categories.SetAlbumHeadingOrder(r.Context(), actor, group, order); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
