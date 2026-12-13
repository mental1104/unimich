package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"time"
)

// TimelineDateStore 在原表中读取进度/候选并登记阶段，不迁移结构或修改媒体文件。
type TimelineDateStore interface {
	// TimelineDateTotals 在 ctx 下读取在线图片统计，数据库错误传播，不替换为假零。
	TimelineDateTotals(context.Context) (domain.TimelineDateTotals, error)
	// TimelineDateImage 判断 id 是否为在线未删除图片，不按 owner 或 visibility 收窄原管理员操作范围。
	TimelineDateImage(context.Context, string) (bool, error)
	// FailedTimelineDates 返回原无 ORDER BY 的最多 100 个失败记录，不额外过滤资产。
	FailedTimelineDates(context.Context) ([]string, error)
	// RecheckProtectedDate 仅核验本次提取后的受保护图片，不重排原片或下游任务。
	RecheckProtectedDate(context.Context, string) error
	// DiscoverTimelineDates 按原元数据就绪/时间边界/状态/顺序读取最多 budget 个候选。
	DiscoverTimelineDates(context.Context, bool, time.Time, int32) ([]domain.TimelineDateCandidate, error)
	// QueueAssetTasks 保存原 queued 及代次；false 保留累计 attempts。
	QueueAssetTasks(context.Context, []string, string, bool) error
	// FailAssetTasks 在 ctx 下保留原固定错误码，不补建已不存在的账本。
	FailAssetTasks(context.Context, []string, string, string) error
}

// TimelineDateQueue 是独立 BullMQ 控制端，生命周期由 app 持有；后台消费继续使用原 worker。
type TimelineDateQueue interface {
	// Enabled 只返回本代是否已创建队列；不访问 Redis，保持停用和早期业务校验的原顺序。
	Enabled() bool
	// Control 读取已启用配置、暂停和原控制字段；停用不读取队列哈希。
	Control(context.Context) (domain.TimelineDateControl, error)
	// Pause/Resume 只改变本独立队列，不清除历史、作业或日期恢复资料。
	Pause(context.Context) error
	Resume(context.Context) error
	// SetBackfill 将原 backfill 保存为字符串 true，不更换 activatedAt。
	SetBackfill(context.Context) error
	// Job 返回 id 的原生当前状态，缺失返回 Exists=false。
	Job(context.Context, string) (domain.TimelineDateJob, error)
	// Remove 删除指定作业；执行中删除错误必须传播，不清理其他任务。
	Remove(context.Context, string) error
	// Add 以固定 id/jobId 和原重试/保留选项投递 freeze-date。
	Add(context.Context, string) error
	// Retry 只重投原 failed 作业，不重置其累计尝试。
	Retry(context.Context, string) error
	// Pending 返回 waiting/active/delayed 总数，用于原 100 个待执行任务预算。
	Pending(context.Context) (int64, error)
}
