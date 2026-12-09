package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerVersionPolicy 是原 newVersionCheck 的已解析配置，不把 release channel 等同环境或预发布版本号。
type WorkerVersionPolicy struct {
	Enabled bool
	Channel string
}

// WorkerVersionConfiguration 使用角色共享缓存读取策略，配置失效由完整 worker 的 ConfigUpdate 入口负责。
type WorkerVersionConfiguration interface {
	WorkerVersionPolicy(ctx context.Context) (WorkerVersionPolicy, error)
}

// WorkerLatestRelease 保留上游响应 version 的原始 JSON，包括缺失/错误类型，因原代码先写元数据再比较版本。
type WorkerLatestRelease struct {
	Version, PublishedAt json.RawMessage
	Null                 bool
}

// WorkerVersionSource 只读取指定 channel 的最新发布，不写版本记录或代替升级动作。
type WorkerVersionSource interface {
	LatestWorkerRelease(ctx context.Context, channel string) (WorkerLatestRelease, error)
}

// WorkerVersionRules 保留原 npm-semver intersects，而非只对三段整数使用大小比较；ctx 可中断规则执行。
type WorkerVersionRules interface {
	WorkerReleaseAvailable(ctx context.Context, channel string, version json.RawMessage) (bool, error)
}

// WorkerVersionState 保留原 version-check-state 的读取/覆盖保存，不与网络请求或通知建立新事务。
type WorkerVersionState interface {
	ReadWorkerVersionState(ctx context.Context) (json.RawMessage, error)
	SaveWorkerVersionState(ctx context.Context, value json.RawMessage) error
}

// WorkerVersionEvents 向原默认 namespace 全客户端发送 on_new_release，不限制为管理员或 owner 房间。
type WorkerVersionEvents interface {
	NotifyWorkerNewRelease(ctx context.Context, value domain.ReleaseNotification) error
}
