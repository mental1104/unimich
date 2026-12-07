package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
)

// FutoSupportLogs 区分原目录建立失败和已创建写流的异步文件错误，不复用普通日志的静默丢弃适配器。
type FutoSupportLogs interface {
	// CreateFutoSupportLog 在 ctx 下创建原支持文件；目录错误返回 error，文件写错误由 writer 交给会话计数。
	CreateFutoSupportLog(context.Context, string) (io.WriteCloser, error)
}

// FutoSupportStore 按原配置行事务扣减支持任务次数；不通过进程内缓存替代持久化计数。
type FutoSupportStore interface {
	// FutoOnboardingConfig 在 ctx 下返回指定 key 的原 JSON，缺失为 nil。
	FutoOnboardingConfig(context.Context, domain.FutoOnboardingKey) (json.RawMessage, error)
	// SetFutoOnboardingConfig 在 ctx 下完整覆盖指定 key，不修改安装身份。
	SetFutoOnboardingConfig(context.Context, domain.FutoOnboardingKey, json.RawMessage) error
	// ConsumeFutoSupportRun 在 ctx 下锁定配置行，正次数扣一并返回扣减前设置；零/缺失返回 nil。
	ConsumeFutoSupportRun(context.Context) (*domain.FutoSupportSettings, error)
}

// FutoSupportCloud 保留真实功能探测及可选流上传，云失败只使支持日志留在本地。
type FutoSupportCloud interface {
	// CloudFeature 在 ctx 下查询固定云后端真实功能位，失败返回 false。
	CloudFeature(context.Context, string) bool
	// OpenFutoSupport 在 ctx 下为 job/settings 建立实际远端会话；失败不影响原任务。
	OpenFutoSupport(context.Context, domain.FutoJobStatus, domain.FutoSupportSettings) (FutoSupportStream, error)
}

// FutoSupportStream 拥有单个远端会话的有界缓冲；Push 不阻塞工具读取，Finish 负责收尾和丢弃计数。
type FutoSupportStream interface {
	// Push 接收实际 line，expendable 标记可优先丢弃的 unchanged 行；不得在此上传本地秘密。
	Push(domain.FutoSupportLine, bool)
	// Finish 有限等待本流全部上传，返回实际 sessionID/丢弃数；只能由任务所有者调用一次。
	Finish() (string, int64)
}
