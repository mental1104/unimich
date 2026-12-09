package events

import (
	"context"
	"log/slog"

	"github.com/vmihailenco/msgpack/v5"
)

// WorkerIntegrityAssetsTrashed 在ctx下沿原空userId发布AssetTrashAll的唯一Notification监听者，不改成广播。
// ids保留重复及输入顺序；Redis异步发布错误仅记录，符合原clientSend不等待传输确认的语义。
func (b *ConfigBus) WorkerIntegrityAssetsTrashed(ctx context.Context, ids []string) error {
	packet, err := msgpack.Marshal([]any{b.uid, map[string]any{"type": 2, "nsp": "/", "data": []any{"on_asset_trash", ids}}, map[string]any{"rooms": []string{""}, "except": []string{}, "flags": map[string]any{}}})
	if err != nil {
		return err
	}
	if err = b.client.Publish(ctx, "socket.io#/##", packet).Err(); err != nil {
		slog.Warn("Worker integrity trash notification publish failed", "error", err)
	}
	return nil
}
