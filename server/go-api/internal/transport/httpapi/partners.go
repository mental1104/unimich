package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// partnerResponse 将对端公开用户与时间线偏好合并；不包含发送者内部资料或令牌。
type partnerResponse struct {
	userResponse
	InTimeline bool `json:"inTimeline"`
}

// partnerDTO 映射 value 的原 mapUser 字段，嵌套用户时间沿用 PG JSON 文本。
func partnerDTO(value domain.Partner) partnerResponse {
	u := userDTO(value.User)
	u.ProfileChangedAt = value.ProfileChangedText
	return partnerResponse{userResponse: u, InTimeline: value.InTimeline}
}

// partnerRoutes 注册五个真实入口，包括旧 POST/{id}；默认拒绝匿名分享身份。
func (s *Server) partnerRoutes(r chi.Router) {
	s.route(r, "GET", "/api/partners", "partner.read", false, s.partnerList)
	s.route(r, "POST", "/api/partners", "partner.create", false, s.partnerCreate)
	s.route(r, "POST", "/api/partners/{id}", "partner.create", false, s.partnerCreateLegacy)
	s.route(r, "PUT", "/api/partners/{id}", "partner.update", false, s.partnerUpdate)
	s.route(r, "DELETE", "/api/partners/{id}", "partner.delete", false, s.partnerDelete)
}

// partnerList 校验 actor/r 的必填 direction 并向 w 输出对端列表，未知 query 按源忽略。
func (s *Server) partnerList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := requiredQuery(r, inputRequirement{Name: "direction", Choices: []string{"shared-by", "shared-with"}}); e != nil {
		return e
	}
	values := r.URL.Query()["direction"]
	if len(values) != 1 || (values[0] != "shared-by" && values[0] != "shared-with") {
		return invalidBody()
	}
	rows, e := s.partners.List(r.Context(), actor, values[0] == "shared-by")
	if e != nil {
		return e
	}
	result := make([]partnerResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, partnerDTO(row))
	}
	writeJSON(w, 200, result)
	return nil
}

// partnerCreate 解码 actor/r 的目标 UUID，向 w 返回真实新增共享及接收者资料。
func (s *Server) partnerCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		SharedWithID *string `json:"sharedWithId" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.SharedWithID == nil || !validID(*body.SharedWithID) {
		return invalidBody()
	}
	return s.partnerCreateFor(w, r, actor, *body.SharedWithID)
}

// partnerCreateFor 在 r 的上下文为 actor 创建 target，向 w 输出 201 或原业务失败。
func (s *Server) partnerCreateFor(w http.ResponseWriter, r *http.Request, actor domain.Actor, target string) error {
	value, e := s.partners.Create(r.Context(), actor, target)
	if e != nil {
		return e
	}
	writeJSON(w, 201, partnerDTO(value))
	return nil
}

// partnerCreateLegacy 读取 actor/r 的旧路径目标 UUID，转入同一业务并向 w 响应。
func (s *Server) partnerCreateLegacy(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	return s.partnerCreateFor(w, r, actor, id)
}

// partnerUpdate 校验 actor/r 的来源 UUID 与严格布尔值，向 w 返回更新后的发送者资料。
func (s *Server) partnerUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	var body struct {
		InTimeline *bool `json:"inTimeline" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.InTimeline == nil {
		return invalidBody()
	}
	value, e := s.partners.Update(r.Context(), actor, id, *body.InTimeline)
	if e != nil {
		return e
	}
	writeJSON(w, 200, partnerDTO(value))
	return nil
}

// partnerDelete 撤销 actor/r 的单向目标关系，向 w 返回 204，不删除原片或反向关系。
func (s *Server) partnerDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	if e := s.partners.Remove(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
