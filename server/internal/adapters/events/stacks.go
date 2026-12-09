package events

import (
	"context"
	"github.com/vmihailenco/msgpack/v5"
)

// StacksChanged 在 ctx 下向原 userID 房间发布无参数叠放刷新，供 API Socket.IO Redis adapter 送达客户端。
// 不需要在 worker 内启动 HTTP/Socket.IO 服务，不广播给其他用户，也不携带资产路径。
func (b *ConfigBus) StacksChanged(ctx context.Context, userID string) error {
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_asset_stack_update"}}, map[string]any{"rooms": []string{userID}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, "socket.io#/#"+userID+"#", packet).Err()
}
