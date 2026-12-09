package events

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/vmihailenco/msgpack/v5"
)

// SendWorkerFollowUp 在ctx下向owner房间发布原就绪事件；payload必须是可解析JSON，传输失败只诊断。
// 该方法不广播到其他用户，也不启动HTTP服务器；返回nil不代表最终客户端已接收。
func (b *ConfigBus) SendWorkerFollowUp(ctx context.Context, owner, event string, payload json.RawMessage) error {
	var data any
	if err := json.Unmarshal(payload, &data); err != nil {
		return err
	}
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{event, data}}, map[string]any{"rooms": []string{owner}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err = b.client.Publish(ctx, "socket.io#/#"+owner+"#", packet).Err(); err != nil {
		slog.Warn("Worker ready notification publish failed", "event", event, "error", err)
	}
	return nil
}
