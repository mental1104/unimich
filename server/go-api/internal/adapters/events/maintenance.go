package events

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/vmihailenco/msgpack/v5"
)

// maintenanceClient 在 ctx 下向原 room 发送 event/value；空 room 为广播，不保存 JWT 或密钥。
func (b *ConfigBus) maintenanceClient(ctx context.Context, room, event string, value any) error {
	// MessagePack 不读取 json 标签；先转为公开 JSON 形状，避免导出 Go 字段名或省略字段的零值。
	raw, e := json.Marshal(value)
	if e != nil {
		return e
	}
	var body any
	if e = json.Unmarshal(raw, &body); e != nil {
		return e
	}
	rooms := []string{}
	if room != "" {
		rooms = append(rooms, room)
	}
	packet, e := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{event, body}}, map[string]any{"rooms": rooms, "except": []string{}, "flags": map[string]any{}}})
	if e != nil {
		return e
	}
	channel := "socket.io#/#"
	if room != "" {
		channel += room + "#"
	}
	return b.client.Publish(ctx, channel, packet).Err()
}

// maintenanceServer 在 ctx 下以原 serverSideEmit 格式发布 event/value，不等待其他服务重建结束。
func (b *ConfigBus) maintenanceServer(ctx context.Context, event string, value any) error {
	packet, e := json.Marshal(map[string]any{"uid": b.uid, "type": 6, "data": []any{event, value}})
	if e != nil {
		return e
	}
	return b.client.Publish(ctx, "socket.io-request#/#", packet).Err()
}

// MaintenanceRestart 向 ctx 下的客户端和原 worker 发送 active 状态，保留 AppRestartV1/AppRestart 协议。
func (b *ConfigBus) MaintenanceRestart(ctx context.Context, active bool) error {
	state := map[string]bool{"isMaintenanceMode": active}
	if e := b.maintenanceClient(ctx, "", "AppRestartV1", state); e != nil {
		return e
	}
	return b.maintenanceServer(ctx, "AppRestart", state)
}

// MaintenanceStatus 在 ctx 下发布完整私有及脱敏公开 status，并通知其他维护服务同步内存状态。
func (b *ConfigBus) MaintenanceStatus(ctx context.Context, status domain.MaintenanceStatus) error {
	if e := b.maintenanceClient(ctx, "private", "MaintenanceStatusV1", status); e != nil {
		return e
	}
	public := status
	if public.Error != "" {
		public.Error = "Something went wrong, see logs!"
	}
	if e := b.maintenanceClient(ctx, "public", "MaintenanceStatusV1", public); e != nil {
		return e
	}
	return b.maintenanceServer(ctx, "MaintenanceStatus", status)
}
