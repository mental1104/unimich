package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// ClientEvents 是已有 Socket.IO 客户端通知端口；字段映射由 transport 负责，不把 HTTP DTO 引入应用层。
type ClientEvents interface {
	// AssetHidden 在 ctx 下向 userID 房间发送已隐藏的 id；不向其他用户暴露关联视频。
	AssetHidden(ctx context.Context, userID, id string) error
	// AssetUpdated 为 actor 的用户房间发送 ctx 下写入后的裸资产 row，保留原单项/批量查询加载的关系，不扩大接收范围。
	AssetUpdated(ctx context.Context, actor domain.Actor, row domain.AssetDetail) error
	// SessionDeleted 延迟通知 id 的会话房间；ctx 仅约束调用，不在 HTTP 结束后取消原 500ms 通知。
	SessionDeleted(ctx context.Context, id string)
}
