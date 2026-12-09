package ports

import (
	"context"
	"time"
)

// SessionCleanupStore 删除至少 90 天未活动或已到期的会话，不依赖 HTTP 身份。
// cutoff 为不活动边界，now 为同一次任务的到期边界；两个边界均包含等于。
// ctx 取消或数据库失败时返回错误；返回值只统计直接删除的会话数，不含外键级联行。
type SessionCleanupStore interface {
	CleanupExpiredSessions(ctx context.Context, cutoff, now time.Time) (int64, error)
}
