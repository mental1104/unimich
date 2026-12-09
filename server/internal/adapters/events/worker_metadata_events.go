package events

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/vmihailenco/msgpack/v5"
)

// SendWorkerMetadataAssetUpdate 在ctx下发布原on_asset_update公开payload到owner房间，不启动HTTP/Socket.IO服务。
// payload来自原通知映射；Redis异步发布失败沿clientSend语义只记诊断，不让已经提交的元数据失败。
func (b *ConfigBus) SendWorkerMetadataAssetUpdate(ctx context.Context, owner string, payload json.RawMessage) error {
	var data any
	if err := json.Unmarshal(payload, &data); err != nil {
		return err
	}
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_asset_update", data}}, map[string]any{"rooms": []string{owner}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err = b.client.Publish(ctx, "socket.io#/#"+owner+"#", packet).Err(); err != nil {
		slog.Warn("Worker metadata update publish failed", "error", err)
	}
	return nil
}

// AssetHidden 在ctx下为原LivePhoto隐藏事件发布单一资产ID，不向其他房间广播或启动Socket.IO服务。
// Redis异步传输失败保持原clientSend诊断语义；调用成功不代表最终客户端已接收。
func (b *ConfigBus) AssetHidden(ctx context.Context, owner, id string) error {
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_asset_hidden", id}}, map[string]any{"rooms": []string{owner}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err = b.client.Publish(ctx, "socket.io#/#"+owner+"#", packet).Err(); err != nil {
		slog.Warn("Worker metadata hidden publish failed", "error", err)
	}
	return nil
}
