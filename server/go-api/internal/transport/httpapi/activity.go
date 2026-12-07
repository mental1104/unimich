package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// activityResponse 仅公开 mapActivity/mapUser 字段；comment 与 assetId 显式保留 null。
type activityResponse struct {
	ID        string       `json:"id"`
	CreatedAt string       `json:"createdAt"`
	User      userResponse `json:"user"`
	AssetID   *string      `json:"assetId"`
	Type      string       `json:"type"`
	Comment   *string      `json:"comment"`
}

// activityDTO 将 value 映射为既有活动正文，不暴露用户内部状态或凭据。
func activityDTO(value domain.Activity) activityResponse {
	kind := "comment"
	if value.Liked {
		kind = "like"
	}
	user := userDTO(value.User)
	user.ProfileChangedAt = value.ProfileChangedText
	return activityResponse{ID: value.ID, CreatedAt: dateTime(value.CreatedAt), User: user, AssetID: value.AssetID, Type: kind, Comment: value.Comment}
}

// activityRoutes 注册四个真实用例，API Key 各 scope 独立，分享身份保持原控制器默认拒绝。
func (s *Server) activityRoutes(r chi.Router) {
	s.route(r, "GET", "/api/activities", "activity.read", false, s.activityList)
	s.route(r, "GET", "/api/activities/statistics", "activity.statistics", false, s.activityStats)
	s.route(r, "POST", "/api/activities", "activity.create", false, s.activityCreate)
	s.route(r, "DELETE", "/api/activities/{id}", "activity.delete", false, s.activityDelete)
}

// activityList 将 actor/r 的过滤送入用例，按原顺序返回非 nil 公开列表。
func (s *Server) activityList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q, e := activityQuery(r, false)
	if e != nil {
		return e
	}
	rows, e := s.activities.List(r.Context(), actor, q)
	if e != nil {
		return e
	}
	result := make([]activityResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, activityDTO(row))
	}
	writeJSON(w, 200, result)
	return nil
}

// activityStats 检查 actor 的 album/asset query，向 w 输出计数，取消传播到数据库。
func (s *Server) activityStats(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q, e := activityQuery(r, true)
	if e != nil {
		return e
	}
	value, e := s.activities.Statistics(r.Context(), actor, q.AlbumID, q.AssetID)
	if e != nil {
		return e
	}
	writeJSON(w, 200, value)
	return nil
}

// activityCreate 读取 actor/r 的严格已知类型输入，保留评论原空白，重复点赞向 w 返回 200。
func (s *Server) activityCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, e := activityCreateInput(r)
	if e != nil {
		return e
	}
	value, duplicate, e := s.activities.Create(r.Context(), actor, body)
	if e != nil {
		return e
	}
	status := 201
	if duplicate {
		status = 200
	}
	writeJSON(w, status, activityDTO(value))
	return nil
}

// activityDelete 校验 actor 请求的 id，成功向 w 返回无正文 204。
func (s *Server) activityDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	if e := s.activities.Delete(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}
