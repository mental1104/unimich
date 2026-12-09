package application

import (
	"context"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// SessionCleanup 实现原 SessionCleanup 任务的 90 日不活动及显式到期清理规则。
// 不管理消费者或定时器；队列适配器负责控制执行、重试与完成状态。
type SessionCleanup struct{ store ports.SessionCleanupStore }

// NewSessionCleanup 借用 store，连接池仍由进程装配层持有并关闭。
func NewSessionCleanup(store ports.SessionCleanupStore) *SessionCleanup {
	return &SessionCleanup{store: store}
}

// Run 在 ctx 下以 now 为本次任务的时间基准清理会话，返回直接删除行数。
// now 的时区由调用者指定；按日历减 90 天，与原 Luxon minus({days:90}) 保持夏令时语义。
// 取消和存储错误保留给队列层，不伪造成功，也不在业务层无限重试。
func (s *SessionCleanup) Run(ctx context.Context, now time.Time) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	cutoff, err := domain.WorkerCalendarBefore(now, 90)
	if err != nil {
		return 0, err
	}
	return s.store.CleanupExpiredSessions(ctx, cutoff, now)
}
