package events

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/vmihailenco/msgpack/v5"
	"log/slog"
)

// NotifyWorkerNewRelease 沿用原 on_new_release 全客户端广播；传输失败只诊断，保持同步 emit 边界。
func (b *ConfigBus) NotifyWorkerNewRelease(ctx context.Context, value domain.ReleaseNotification) error {
	// 先按原 JSON DTO 投影，避免 MessagePack 把 json.RawMessage 编成二进制或丢失 json 字段名。
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_new_release", payload}}, map[string]any{"rooms": []string{}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err := b.client.Publish(ctx, "socket.io#/#", packet).Err(); err != nil {
		slog.Warn("Worker release notification publish failed", "error", err)
	}
	return nil
}
