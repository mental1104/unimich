package httpapi

import (
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// peopleRelationRoutes 注册原八个聚类组入口及三个人物授权入口；均独立检查 API key scope。
func (s *Server) peopleRelationRoutes(r chi.Router) {
	s.route(r, "GET", "/api/cluster-groups/requests", "clusterGroupRequest.read", false, s.clusterRequests)
	s.route(r, "POST", "/api/cluster-groups/requests/{id}/accept", "clusterGroupRequest.create", false, s.clusterAccept)
	s.route(r, "DELETE", "/api/cluster-groups/requests/{id}", "clusterGroupRequest.delete", false, s.clusterRequestDelete)
	s.route(r, "GET", "/api/cluster-groups/{id}/requests", "clusterGroupRequest.read", false, s.clusterRequests)
	s.route(r, "GET", "/api/cluster-groups/{id}/users", "clusterGroup.read", false, s.clusterUsers)
	s.route(r, "PUT", "/api/cluster-groups/{id}/requests", "clusterGroupRequest.create", false, s.clusterInvite)
	s.route(r, "POST", "/api/cluster-groups/{id}/regenerate-people", "clusterGroup.admin", false, s.clusterRegenerate)
	s.route(r, "POST", "/api/cluster-groups/{id}/leave", "clusterGroup.leave", false, s.clusterLeave)
	s.route(r, "GET", "/api/people/users", "person.read", false, s.personShares)
	s.route(r, "PUT", "/api/people/users", "person.update", false, s.personShare)
	s.route(r, "DELETE", "/api/people/users", "person.update", false, s.personUnshare)
}

// clusterRequestDTO 输出 row 的四个原字段，日期沿用 JavaScript 毫秒格式。
func clusterRequestDTO(row domain.ClusterRequest) map[string]any {
	return map[string]any{"id": row.ID, "clusterGroupId": row.ClusterGroupID, "userId": row.UserID, "createdAt": dateTime(row.CreatedAt)}
}

// clusterRequests 校验 actor/r 可选组 ID，向 w 输出真实创建时间顺序的邀请。
func (s *Server) clusterRequests(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var group *string
	if id := chi.URLParam(r, "id"); id != "" {
		if !validID(id) {
			return invalidBody()
		}
		group = &id
	}
	rows, e := s.relations.Requests(r.Context(), actor, group)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, clusterRequestDTO(row))
	}
	writeJSON(w, 200, out)
	return nil
}

// clusterUsers 校验 actor/r 的组权限，向 w 输出成员公开字段，禁止密码与管理字段进入响应。
func (s *Server) clusterUsers(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	users, e := s.relations.Users(r.Context(), actor, id)
	if e != nil {
		return e
	}
	out := make([]userResponse, 0, len(users))
	for _, u := range users {
		out = append(out, userDTO(u))
	}
	writeJSON(w, 200, out)
	return nil
}

// clusterInvite 校验 actor/r 的原 userId v4 DTO，向 w 区分新邀请 201 与重复邀请 200。
func (s *Server) clusterInvite(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var body struct {
		UserID *string `json:"userId" required:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if body.UserID == nil || !validID(*body.UserID) {
		return invalidBody()
	}
	row, inserted, e := s.relations.Invite(r.Context(), actor, id, *body.UserID)
	if e != nil {
		return e
	}
	status := 200
	if inserted {
		status = 201
	}
	writeJSON(w, status, clusterRequestDTO(row))
	return nil
}

// clusterAccept 校验 actor/r 的邀请并完成真实迁移；w 的 204 仅表示同步阶段完成。
func (s *Server) clusterAccept(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.relations.Accept(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// clusterRequestDelete 校验 actor/r 的撤销权限，向 w 返回原无正文 204。
func (s *Server) clusterRequestDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.relations.DeleteRequest(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// clusterRegenerate 在 actor/r 授权后投递原 worker 作业，w 不宣称识别已经完成。
func (s *Server) clusterRegenerate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.relations.Regenerate(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// clusterLeave 校验 actor/r 的成员身份并迁出，向 w 返回原 204；不接受最后一位成员迁出。
func (s *Server) clusterLeave(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	if e = s.relations.Leave(r.Context(), actor, id); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// personShareRole 检查原 role 字符串，大小写变体和空串均无效。
func personShareRole(role string) bool { return role == "read" || role == "write" || role == "admin" }

// personShares 验证 actor/r 的可选 UUID、方向和角色过滤，向 w 输出公开方向关系。
func (s *Server) personShares(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	query := domain.PersonShareQuery{}
	for field, target := range map[string]**string{"personId": &query.PersonID, "sharedById": &query.SharedByID, "sharedWithId": &query.SharedWithID, "role": &query.Role} {
		if values, ok := r.URL.Query()[field]; ok {
			if len(values) != 1 {
				return invalidBody()
			}
			value := values[0]
			if field == "role" {
				if !personShareRole(value) {
					return invalidBody()
				}
			} else if !personAnyUUID.MatchString(value) {
				return invalidBody()
			}
			*target = &value
		}
	}
	if values, ok := r.URL.Query()["direction"]; ok {
		if len(values) != 1 || (values[0] != "shared-by" && values[0] != "shared-with") {
			return invalidBody()
		}
		query.Direction = values[0]
	}
	rows, e := s.relations.Shares(r.Context(), actor, query)
	if e != nil {
		return e
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		by, with := personUserDTO(row.SharedBy), personUserDTO(row.SharedWith)
		delete(by, "role")
		delete(with, "role")
		out = append(out, map[string]any{"personId": row.PersonID, "sharedById": row.SharedByID, "sharedWithId": row.SharedWithID, "role": row.Role, "sharedBy": by, "sharedWith": with})
	}
	writeJSON(w, 200, out)
	return nil
}

// uniquePersonIDs 保留 ids 原字符串去重及 UUID 任意版本校验，不把大小写不同的项合并。
func uniquePersonIDs(ids []string) bool {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !personAnyUUID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// personShare 校验 actor/r 的 personIds/everyone 输入；显式空列表优先于 type，w 返回原空正文 200。
func (s *Server) personShare(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		PersonIDs *[]string `json:"personIds"`
		Type      *string   `json:"type"`
		UserIDs   *[]string `json:"sharedWithIds" required:"true"`
		Role      *string   `json:"role" required:"true" enum:"read|write|admin"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.UserIDs == nil || body.Role == nil || !personShareRole(*body.Role) || !uniquePersonIDs(*body.UserIDs) || (body.PersonIDs == nil && body.Type == nil) || (body.Type != nil && *body.Type != "everyone") {
		return invalidBody()
	}
	input := domain.PersonShareUpsert{UserIDs: *body.UserIDs, Role: *body.Role}
	if body.PersonIDs != nil {
		input.PersonIDs = *body.PersonIDs
		if input.PersonIDs == nil {
			input.PersonIDs = []string{}
		}
		if !uniquePersonIDs(input.PersonIDs) {
			return invalidBody()
		}
	}
	if e := s.relations.Share(r.Context(), actor, input); e != nil {
		return e
	}
	w.WriteHeader(200)
	return nil
}

// personUnshare 校验 actor/r 的完整数组后删除授权，w 返回原 200，不把无关 owner 授权一并删除。
func (s *Server) personUnshare(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body []domain.PersonShareDelete
	if e := decode(r, &body); e != nil {
		return e
	}
	if body == nil {
		return invalidBody()
	}
	for _, item := range body {
		if !personAnyUUID.MatchString(item.PersonID) || !personAnyUUID.MatchString(item.SharedWithID) || (item.SharedByID != nil && !personAnyUUID.MatchString(*item.SharedByID)) {
			return invalidBody()
		}
	}
	if e := s.relations.Unshare(r.Context(), actor, body); e != nil {
		return e
	}
	w.WriteHeader(200)
	return nil
}
