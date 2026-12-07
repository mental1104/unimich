package ports

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// IphonePreparationStore 借用原数据库，不读取原片；跨进程控制必须持有原锁 852。
type IphonePreparationStore interface {
	// IphonePreparationCounts 在 ctx 下按目标库 id 读取真实就绪数；已删除库返回零。
	IphonePreparationCounts(context.Context, string) (domain.IphonePreparationCounts, error)
	// WithIphonePreparationLock 在 ctx 下串行执行 callback，读取及投递失败仍释放专属会话锁。
	WithIphonePreparationLock(context.Context, func() error) error
}

// IphonePreparationQueue 只控制独立队列；消费、指纹计算及自动接续由原 microservices 拥有。
type IphonePreparationQueue interface {
	// Enabled 返回本进程是否初始化原队列，停用时不读取旧任务。
	Enabled() bool
	// Paused 返回 ctx 下真实暂停标记，不由任务状态推测。
	Paused(context.Context) (bool, error)
	// Job 返回库 id 的固定任务及原生状态；缺失不是完成。
	Job(context.Context, string) (domain.IphonePreparationJob, error)
	// Control 读取库 id 的原接续记录，非法上限必须拒绝。
	Control(context.Context, string) (domain.IphonePreparationControl, error)
	// SetControl 原子保存 id 的模式与上限，不修改其他库或字段。
	SetControl(context.Context, string, bool, int) error
	// Pause/Resume 只修改指纹队列，不清空执行中批次或原任务。
	Pause(context.Context) error
	Resume(context.Context) error
	// Add 在 ctx 下投递以库 id 去重的 prepare 批次，limit 是文件数上限。
	Add(context.Context, string, int) error
	// Remove 仅在调用者确认 completed 且持有 852 时删除 id，不强制删除锁定任务。
	Remove(context.Context, string) error
	// Retry 只重投 id 的失败批次，不修改接续意图或覆盖历史完成指纹。
	Retry(context.Context, string) error
}
