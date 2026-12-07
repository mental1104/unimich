package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"time"
)

// FutoJobStore 操作原任务账本、统计和恢复继续标记；领取顺序和锁在数据库内保证，不用内存列表代替持久化状态。
type FutoJobStore interface {
	// FutoJob 读取指定实际任务，缺失返回 nil；FutoJobs 按原 queuedAt/sequence 逆序读取指定仓库。
	FutoJob(context.Context, string) (*domain.FutoJobRecord, error)
	FutoJobs(context.Context, string) ([]domain.FutoJobRecord, error)
	// ClaimFutoJob 只领取队首且类型已迁移的 queued 任务；未支持的队首保留，不跳过它重排队列。
	ClaimFutoJob(context.Context, []string, time.Time) (*domain.FutoJobRecord, error)
	// ReconcileFutoJobs 将本实例持锁启动时遗留活动任务标为 incomplete，返回真实受影响行。
	ReconcileFutoJobs(context.Context, time.Time) ([]domain.FutoJobRecord, error)
	// ReconcileFutoJobsExcept 保留当前运行 id，其他已恢复的原活动任务标为 incomplete。
	ReconcileFutoJobsExcept(context.Context, string, time.Time) ([]domain.FutoJobRecord, error)
	// PersistRunningFutoJob 按原 DO NOTHING 保存当前运行记录；不保存进度、终态或重写现存行。
	PersistRunningFutoJob(context.Context, domain.FutoJobRecord) error
	// FinishFutoJob 按原 upsert 保存真实终态；原行被删除时也能恢复运行记录。
	FinishFutoJob(context.Context, domain.FutoJobRecord, string, json.RawMessage, time.Time) (domain.FutoJobRecord, error)
	// QueueFutoJob 一次写入原任务，返回实际公开/内部记录，不执行或提前标记完成。
	QueueFutoJob(context.Context, string, string, json.RawMessage) (domain.FutoJobRecord, error)
	// QueueInactiveFutoJob 在原 name 锁下检查 queued/running 并入队；已活动返回 nil，不发重复事件。
	QueueInactiveFutoJob(context.Context, string, string, json.RawMessage) (*domain.FutoJobRecord, error)
	// SetFutoRestoreAwaitingContinue 在真实恢复后保存原继续标记，不修改其他引导配置。
	SetFutoRestoreAwaitingContinue(context.Context, bool) error
	// CancelQueuedFutoJob 仅将 queued 改成 cancelled，其他状态不受影响，未改到行返回 nil。
	CancelQueuedFutoJob(context.Context, string, time.Time) (*domain.FutoJobRecord, error)
	// CancelQueuedFutoRepositoryJobs 一次取消指定仓库全部 queued，返回实际受影响行以发布原事件。
	CancelQueuedFutoRepositoryJobs(context.Context, string, time.Time) ([]domain.FutoJobRecord, error)
	// SaveFutoJobMetrics 局部更新原统计并返回公开 JSON，不伪造工具未读到的大小。
	SaveFutoJobMetrics(context.Context, string, domain.FutoMetricPatch) (json.RawMessage, error)
}

// FutoJobEvents 保留原任务事件与仓库统计事件，数据必须来自实际持久化/工具反馈。
type FutoJobEvents interface {
	FutoScheduleEvents
	FutoRepositoryEvents
	JobUpdated(context.Context, string, string, json.RawMessage) error
	JobProgressed(context.Context, string, string, domain.FutoJobProgress) error
	// JobCancelled 广播原运行任务取消通知，跨实例消费由后续订阅链路补齐。
	JobCancelled(context.Context, string) error
}

// FutoJobLogs 为原 statePath 下日志提供实际输出；无法创建目录时允许与原版一样无日志运行。
type FutoJobLogs interface {
	CreateFutoJobLog(context.Context, string) (io.WriteCloser, error)
	// OpenFutoJobLog 在 ctx 下按原 statePath 解析 path，可选择原 support 后缀；返回实际流/属性、目录标志及错误。
	// 目录标志为 true 时不返回流；Stat 失败返回 ErrNotFound，成功流由调用者关闭，不做内容脱敏。
	OpenFutoJobLog(context.Context, string, bool) (io.ReadSeekCloser, domain.MediaFileStat, bool, error)
}

// FutoResticJobs 用真实原工具执行备份和读取，不在命令参数或日志中输出派生密码。
type FutoResticJobs interface {
	RunFutoRestic(context.Context, domain.FutoResticParameters, []string, func(json.RawMessage)) ([]json.RawMessage, error)
}
