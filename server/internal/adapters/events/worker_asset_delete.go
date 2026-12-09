package events

import (
	"context"
	"github.com/vmihailenco/msgpack/v5"
	"log/slog"
)

// NotifyWorkerAssetDeleted 向原 owner 房间发送 on_asset_delete(id)，不在 worker 启动 Socket.IO HTTP 服务。
// ctx 限制实际发布；序列化错误对应同步 emit 错误，异步 Redis 传输失败只记诊断，沿用原通知不阻止后续清理语义。
func (b *ConfigBus) NotifyWorkerAssetDeleted(ctx context.Context, owner, id string) error {
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_asset_delete", id}}, map[string]any{"rooms": []string{owner}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err := b.client.Publish(ctx, "socket.io#/#"+owner+"#", packet).Err(); err != nil {
		slog.Warn("Worker asset deletion notification publish failed", "error", err)
	}
	return nil
}
