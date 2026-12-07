package events

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/vmihailenco/msgpack/v5"
)

// UserNotification 在 ctx 下向 user 房间发布 row 的原 on_notification 事件，JSON data 必须作为对象编码而非二进制。
func (b *ConfigBus) UserNotification(ctx context.Context, user string, row domain.Notification) error {
	body := map[string]any{"id": row.ID, "createdAt": row.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"), "level": row.Level, "type": row.Type, "title": row.Title}
	if row.Description != nil {
		body["description"] = *row.Description
	}
	if row.ReadAt != nil {
		body["readAt"] = row.ReadAt.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	if len(row.Data) > 0 {
		var data any
		if e := json.Unmarshal(row.Data, &data); e != nil {
			return e
		}
		body["data"] = data
	}
	packet, e := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_notification", body}}, map[string]any{"rooms": []string{user}, "except": []string{}, "flags": map[string]any{}}})
	if e != nil {
		return e
	}
	return b.client.Publish(ctx, "socket.io#/#"+user+"#", packet).Err()
}
