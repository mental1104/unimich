package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// notificationResponse 严格保留原字段省略规则，空 description 与空对象 data 仍输出。
type notificationResponse struct {
	ID          string          `json:"id"`
	CreatedAt   string          `json:"createdAt"`
	Level       string          `json:"level"`
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	Description *string         `json:"description,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
	ReadAt      *string         `json:"readAt,omitempty"`
}

// notificationDTO 将 row 映射为无 owner/updateId 的原公开通知，日期为 JS 毫秒格式。
func notificationDTO(row domain.Notification) notificationResponse {
	return notificationResponse{ID: row.ID, CreatedAt: dateTime(row.CreatedAt), Level: row.Level, Type: row.Type, Title: row.Title, Description: row.Description, Data: row.Data, ReadAt: nullableDate(row.ReadAt)}
}

// notificationRoutes 注册用户六个入口和真实管理员创建，不注册尚未移植的邮件/模板占位接口。
func (s *Server) notificationRoutes(r chi.Router) {
	s.route(r, "GET", "/api/notifications", "notification.read", false, s.notificationList)
	s.route(r, "PUT", "/api/notifications", "notification.update", false, s.notificationUpdateAll)
	s.route(r, "DELETE", "/api/notifications", "notification.delete", false, s.notificationDeleteAll)
	s.route(r, "GET", "/api/notifications/{id}", "notification.read", false, s.notificationGet)
	s.route(r, "PUT", "/api/notifications/{id}", "notification.update", false, s.notificationUpdate)
	s.route(r, "DELETE", "/api/notifications/{id}", "notification.delete", false, s.notificationDelete)
	s.route(r, "POST", "/api/admin/notifications", "notification.create", true, s.notificationCreate)
}

// notificationLevel 校验 value 的原四个级别，不接受大小写变体。
func notificationLevel(value string) bool {
	switch value {
	case "success", "error", "warning", "info":
		return true
	}
	return false
}

// notificationType 校验 value 的原通知类型，创建缺失时由控制器明确填充 Custom。
func notificationType(value string) bool {
	switch value {
	case "JobFailed", "BackupFailed", "SystemMessage", "AlbumInvite", "AlbumUpdate", "ClusterGroupRequest", "Custom":
		return true
	}
	return false
}

// notificationList 校验 actor/r 的过滤条件，向 w 返回当前用户的未删除通知。
func (s *Server) notificationList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q := domain.NotificationQuery{}
	for _, name := range []string{"id", "level", "type", "unread"} {
		values, ok := r.URL.Query()[name]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		value := values[0]
		switch name {
		case "id":
			if !validID(value) {
				return invalidBody()
			}
			q.ID = &value
		case "level":
			if !notificationLevel(value) {
				return invalidBody()
			}
			q.Level = &value
		case "type":
			if !notificationType(value) {
				return invalidBody()
			}
			q.Type = &value
		case "unread":
			if value != "true" && value != "false" {
				return invalidBody()
			}
			q.Unread = value == "true"
		}
	}
	rows, e := s.notifications.List(r.Context(), actor, q)
	if e != nil {
		return e
	}
	result := make([]notificationResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, notificationDTO(row))
	}
	writeJSON(w, 200, result)
	return nil
}

// notificationID 校验 r 路径中的原 UUID，非法值不进入数据库。
func notificationID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return "", invalidBody()
	}
	return id, nil
}

// notificationGet 为 actor/r 执行原 get 规则，向 w 返回软删除记录或原业务错误。
func (s *Server) notificationGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	row, e := s.notifications.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, notificationDTO(row))
	return nil
}

// notificationPatch 解析 raw 的可空 readAt，空字节表示缺失；JSON 字符串必须是合法 ISO 日期。
func notificationPatch(raw json.RawMessage) (domain.NotificationPatch, error) {
	p := domain.NotificationPatch{SetRead: len(raw) > 0}
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return p, nil
	}
	var value string
	if e := json.Unmarshal(raw, &value); e != nil {
		return p, invalidBody()
	}
	date, e := parseSharedTime(value)
	if e != nil {
		return p, invalidBody()
	}
	p.ReadAt = &date
	return p, nil
}

// notificationUpdate 解码 actor/r 的可空补丁，向 w 返回更新后公开 DTO。
func (s *Server) notificationUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	var body struct {
		ReadAt json.RawMessage `json:"readAt" nullable:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	patch, e := notificationPatch(body.ReadAt)
	if e != nil {
		return e
	}
	row, e := s.notifications.Update(r.Context(), actor, id, patch)
	if e != nil {
		return e
	}
	writeJSON(w, 200, notificationDTO(row))
	return nil
}

// notificationBulk 解码 r 的必填非空 ids，可选 update 同时解析 readAt；保留重复 ID。
func notificationBulk(r *http.Request, update bool) ([]string, domain.NotificationPatch, error) {
	var body struct {
		IDs    []string        `json:"ids" required:"true"`
		ReadAt json.RawMessage `json:"readAt" nullable:"true"`
	}
	if e := decode(r, &body); e != nil {
		return nil, domain.NotificationPatch{}, e
	}
	if len(body.IDs) == 0 {
		return nil, domain.NotificationPatch{}, invalidBody()
	}
	for _, id := range body.IDs {
		if !validID(id) {
			return nil, domain.NotificationPatch{}, invalidBody()
		}
	}
	if !update {
		return body.IDs, domain.NotificationPatch{}, nil
	}
	p, e := notificationPatch(body.ReadAt)
	return body.IDs, p, e
}

// notificationUpdateAll 先验证 actor/r 整个批次再写入，向 w 返回无正文 204。
func (s *Server) notificationUpdateAll(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	ids, p, e := notificationBulk(r, true)
	if e != nil {
		return e
	}
	if e = s.notifications.UpdateAll(r.Context(), actor, ids, p); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// notificationDeleteAll 只软删除 actor/r 的授权批次，向 w 返回无正文 204。
func (s *Server) notificationDeleteAll(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	ids, _, e := notificationBulk(r, false)
	if e != nil {
		return e
	}
	if e = s.notifications.Delete(r.Context(), actor, ids); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// notificationDelete 软删除 actor/r 的单条通知，重复删除仍刷新时间并返回 204。
func (s *Server) notificationDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := notificationID(r)
	if e != nil {
		return e
	}
	if e = s.notifications.Delete(r.Context(), actor, []string{id}); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// notificationCreate 校验管理员 actor/r 的原 DTO，忽略合法 readAt 后保存并向 w 返回 201；不额外发送消息。
func (s *Server) notificationCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		UserID      *string         `json:"userId"`
		Title       *string         `json:"title"`
		Level       *string         `json:"level"`
		Type        *string         `json:"type"`
		Description *string         `json:"description" nullable:"true"`
		Data        json.RawMessage `json:"data"`
		ReadAt      json.RawMessage `json:"readAt" nullable:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.UserID == nil || !validID(*body.UserID) || body.Title == nil {
		return invalidBody()
	}
	level, kind := "info", "Custom"
	if body.Level != nil {
		if !notificationLevel(*body.Level) {
			return invalidBody()
		}
		level = *body.Level
	}
	if body.Type != nil {
		if !notificationType(*body.Type) {
			return invalidBody()
		}
		kind = *body.Type
	}
	if len(body.Data) > 0 {
		v := bytes.TrimSpace(body.Data)
		if len(v) == 0 || v[0] != '{' {
			return invalidBody()
		}
	}
	if _, e := notificationPatch(body.ReadAt); e != nil {
		return e
	}
	row, e := s.notifications.Create(r.Context(), actor, domain.NotificationCreate{UserID: *body.UserID, Title: *body.Title, Level: level, Type: kind, Description: body.Description, Data: body.Data})
	if e != nil {
		return e
	}
	writeJSON(w, 201, notificationDTO(row))
	return nil
}
