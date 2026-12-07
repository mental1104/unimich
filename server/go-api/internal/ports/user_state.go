package ports

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// UserStateStore 承担身份模块的会话、metadata 和用户状态持久化，ctx 取消必须传播到数据库。
type UserStateStore interface {
	// UserByStorageLabel 查找使用 label 的账号，缺失返回 ErrNotFound，ctx 控制查询。
	UserByStorageLabel(ctx context.Context, label string) (domain.User, error)
	// ChildSession 保存 input 的父关系、摘要和到期时间，返回真实会话，不保存原始 token。
	ChildSession(ctx context.Context, input domain.SessionCreate) (domain.Session, error)
	// Sessions 读取 userID 未过期会话，按最后使用与创建时间倒序返回。
	Sessions(ctx context.Context, userID string) ([]domain.Session, error)
	// OwnedSession 只查询 userID 拥有的 id，不存在或越权返回 ErrNotFound。
	OwnedSession(ctx context.Context, userID, id string) (domain.Session, error)
	// ResetSessionSync 修改 userID 的 id 的 pending 标志，返回更新会话。
	ResetSessionSync(ctx context.Context, userID, id string, pending bool) (domain.Session, error)
	// DeleteOwnedSession 只删除 userID 的 id，返回是否删除。
	DeleteOwnedSession(ctx context.Context, userID, id string) (bool, error)
	// SessionPINExpiry 修改 userID 的 id 的解锁截止时间 until，nil 表示锁定，返回是否更新。
	SessionPINExpiry(ctx context.Context, userID, id string, until *time.Time) (bool, error)
	// UserPIN 保存 userID 的 hash，clearSessions 为真时在同一事务锁定全部会话。
	UserPIN(ctx context.Context, userID string, hash *string, clearSessions bool) error
	// PutMetadata 原子保存 userID 的 key 对应 value；value 必须是经应用校验的合法 JSON。
	PutMetadata(ctx context.Context, userID, key string, value json.RawMessage) error
	// DeleteMetadata 删除 userID 的 key，重复删除不报错。
	DeleteMetadata(ctx context.Context, userID, key string) error
	// UserIncludingDeleted 返回 id 的用户，包括软删除状态，缺失返回 ErrNotFound。
	UserIncludingDeleted(ctx context.Context, id string) (domain.User, error)
	// TrashUser 原子标记用户和拥有的相册软删除，force 决定用户 status，返回更新用户。
	TrashUser(ctx context.Context, id string, force bool) (domain.User, error)
	// RestoreUser 原子恢复 id 的用户和拥有的相册，返回更新用户。
	RestoreUser(ctx context.Context, id string) (domain.User, error)
	// CalendarCounts 查询 userID 的 query 区间内每日真实计数，空结果返回空列表。
	CalendarCounts(ctx context.Context, userID string, query domain.CalendarQuery) ([]domain.DayCount, error)
	// UserStatistics 查询 userID 的 query 过滤后的真实资产数量。
	UserStatistics(ctx context.Context, userID string, query domain.AssetStatisticsQuery) (domain.AssetStatistics, error)
}

// BackgroundJobs 是应用发往保留 worker 的业务端口，不向应用暴露 Redis 键或 BullMQ SDK 类型。
type BackgroundJobs interface {
	// DeleteUser 投递真实 UserDelete 任务，userID 必须先由应用确认归属和删除状态，force 表示立即删除。
	DeleteUser(ctx context.Context, userID string, force bool) (string, error)
}
