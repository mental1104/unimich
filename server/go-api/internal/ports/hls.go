package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// HLSStore 只读原流媒体元数据与租约；sessionID 空表示主列表，否则按原媒体列表关联会话和资产。
type HLSStore interface {
	HLSMetadata(ctx context.Context, assetID, sessionID string) (domain.HLSStream, error)
	HLSActiveSession(ctx context.Context, sessionID string) (domain.HLSSession, error)
}

// HLSWait 表示先于广播注册的等待；Wait 受请求 ctx 约束，Close 解除本等待者，不能取消其他请求。
type HLSWait interface {
	Wait(ctx context.Context) error
	Close()
}

// HLSWorker 把原 serverSideEmit 请求与异步回执隔离；timer 按首个相同 key 的监听开始，不缓存已过时结果。
type HLSWorker interface {
	ListenHLS(key string, timeout time.Duration) HLSWait
	SendHLS(ctx context.Context, name string, event domain.HLSEvent) error
	RejectHLS(prefix, reason string)
}

// HLSFiles 限定 owner/session/variant 的只读文件范围，根目录由明确进程配置决定。
type HLSFiles interface {
	ReadyHLS(ctx context.Context, ownerID, sessionID string, variant int, filename string, nonempty bool) bool
	OpenHLS(ctx context.Context, ownerID, sessionID string, variant int, filename string) (domain.HLSFile, error)
}
