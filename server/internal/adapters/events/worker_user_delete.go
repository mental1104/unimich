package events

import (
	"context"
	"github.com/vmihailenco/msgpack/v5"
	"log/slog"
)

// NotifyWorkerUserDeleted 向原默认 Socket.IO namespace 全客户端广播 on_user_delete(id)，不添加 owner 房间。
// ctx 约束发布；沿用原同步 emit 边界，异步传输失败只记诊断，不能宣称客户端已经接收。
func (b *ConfigBus) NotifyWorkerUserDeleted(ctx context.Context, id string) error {
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_user_delete", id}}, map[string]any{"rooms": []string{}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err := b.client.Publish(ctx, "socket.io#/#", packet).Err(); err != nil {
		slog.Warn("Worker user deletion notification publish failed", "error", err)
	}
	return nil
}
