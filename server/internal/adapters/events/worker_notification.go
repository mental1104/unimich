package events

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/vmihailenco/msgpack/v5"
	"log/slog"
)

// NotifyWorkerNotification 在 ctx 下向 owner 房间发布原公开 notification；省略 null 字段，日期使用原毫秒 ISO。
// Redis 的异步传输失败沿原 clientSend 语义只记诊断，返回成功不代表终端客户端已接收。
func (b *ConfigBus) NotifyWorkerNotification(ctx context.Context, owner string, notification domain.Notification) error {
	data := map[string]any{"id": notification.ID, "createdAt": notification.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"), "level": notification.Level, "type": notification.Type, "title": notification.Title}
	if notification.Description != nil {
		data["description"] = *notification.Description
	}
	if notification.ReadAt != nil {
		data["readAt"] = notification.ReadAt.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	if len(notification.Data) > 0 && string(notification.Data) != "null" {
		var value any
		if err := json.Unmarshal(notification.Data, &value); err != nil {
			return err
		}
		data["data"] = value
	}
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_notification", data}}, map[string]any{"rooms": []string{owner}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err := b.client.Publish(ctx, "socket.io#/#"+owner+"#", packet).Err(); err != nil {
		slog.Warn("Worker notification publish failed", "error", err)
	}
	return nil
}
