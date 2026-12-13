package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strings"
)

// albumCategoryRoutes 注册六个真实个人目录入口；共享成员可维护自己的目录，不修改相簿实体。
func (s *Server) albumCategoryRoutes(r chi.Router) {
	p := "/api/fork/album-categories"
	s.route(r, "GET", p, "album.read", false, s.categoryState)
	s.route(r, "POST", p, "album.create", false, s.categoryCreate)
	s.route(r, "PUT", p+"/timeline-exclusion", "album.update", false, s.categoryExclusion)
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
