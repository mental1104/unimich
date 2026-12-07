package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// publicUsers 返回 actor 根据实际配置可见的目录；使用公开 DTO 排除管理员与认证字段。
func (s *Server) publicUsers(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	users, e := s.identity.PublicUsers(r.Context(), actor)
	if e != nil {
		return e
	}
	result := make([]userResponse, 0, len(users))
	for _, user := range users {
		result = append(result, userDTO(user))
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

// publicUser 返回 r 中有效 UUID 用户的公开资料；actor 的目录配置不改变已知 ID 查询语义。
func (s *Server) publicUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if e := hlsUUIDs(r, "id"); e != nil {
		return e
	}
	user, e := s.identity.PublicUser(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, http.StatusOK, userDTO(user))
	return nil
}

// updateAdminOnboarding 校验 r 的必填布尔字段，仅写入引导状态；actor 已通过管理员和 scope 门禁。
func (s *Server) updateAdminOnboarding(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IsOnboarded json.RawMessage `json:"isOnboarded"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if queueJSONType(body.IsOnboarded) != "boolean" {
		return queueTypeIssue("boolean", queueJSONType(body.IsOnboarded), []string{"isOnboarded"})
	}
	var value bool
	if e := json.Unmarshal(body.IsOnboarded, &value); e != nil {
		return e
	}
	if e := s.serverInfo.SetAdminOnboarding(r.Context(), value); e != nil {
		return e
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
