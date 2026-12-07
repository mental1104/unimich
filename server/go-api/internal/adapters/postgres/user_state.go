package postgres

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// UserByStorageLabel 在 ctx 控制下查找 label 对应账号，无结果统一为端口的无行错误。
func (s *IdentityStore) UserByStorageLabel(ctx context.Context, label string) (domain.User, error) {
	r, e := s.queries.FindUserStorageLabel(ctx, &label)
	return s.licensedUser(ctx, r, e)
}

// ChildSession 在 ctx 控制下保存 input 的父会话和到期信息，返回真实持久化会话。
func (s *IdentityStore) ChildSession(ctx context.Context, input domain.SessionCreate) (domain.Session, error) {
	parent := input.ParentID
	r, e := s.queries.CreateChildSession(ctx, sqlcgen.CreateChildSessionParams{Token: input.Hash, UserId: input.UserID, ParentId: &parent, DeviceOS: input.DeviceOS, DeviceType: input.DeviceType, ExpiresAt: input.ExpiresAt})
	return sessionModel(r), e
}

// Sessions 在 ctx 控制下读取 userID 的有效会话，返回非 nil 列表。
func (s *IdentityStore) Sessions(ctx context.Context, userID string) ([]domain.Session, error) {
	rows, err := s.queries.SessionsByUser(ctx, userID)
	result := make([]domain.Session, 0, len(rows))
	for _, row := range rows {
		result = append(result, sessionModel(row))
	}
	return result, err
}

// OwnedSession 在 ctx 控制下限定 userID 查询 id，跨账号与不存在统一为无行错误。
func (s *IdentityStore) OwnedSession(ctx context.Context, userID, id string) (domain.Session, error) {
	row, e := s.queries.OwnedSession(ctx, sqlcgen.OwnedSessionParams{UserId: userID, ID: id})
	return sessionModel(row), databaseError(e)
}

// ResetSessionSync 为 userID 的 id 保存 pending，ctx 控制查询，返回更新会话。
func (s *IdentityStore) ResetSessionSync(ctx context.Context, userID, id string, pending bool) (domain.Session, error) {
	row, e := s.queries.SetSessionSyncReset(ctx, sqlcgen.SetSessionSyncResetParams{UserId: userID, ID: id, IsPendingSyncReset: pending})
	return sessionModel(row), databaseError(e)
}

// DeleteOwnedSession 在 ctx 控制下仅删除 userID 的 id，返回实际删除情况。
func (s *IdentityStore) DeleteOwnedSession(ctx context.Context, userID, id string) (bool, error) {
	n, e := s.queries.DeleteOwnedSession(ctx, sqlcgen.DeleteOwnedSessionParams{UserId: userID, ID: id})
	return n == 1, e
}

// SessionPINExpiry 为 userID 的 id 设置 until，nil 表示锁定，ctx 控制查询，返回是否更新。
func (s *IdentityStore) SessionPINExpiry(ctx context.Context, userID, id string, until *time.Time) (bool, error) {
	n, e := s.queries.SetSessionPINExpiry(ctx, sqlcgen.SetSessionPINExpiryParams{UserId: userID, ID: id, PinExpiresAt: until})
	return n == 1, e
}

// UserPIN 在 ctx 控制的事务中保存 userID 的 hash，clearSessions 为真时同时锁定全部会话。
func (s *IdentityStore) UserPIN(ctx context.Context, userID string, hash *string, clearSessions bool) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	if e = q.SetUserPIN(ctx, sqlcgen.SetUserPINParams{ID: userID, PinCode: hash}); e != nil {
		return e
	}
	if clearSessions {
		if e = q.LockUserSessions(ctx, userID); e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}

// PutMetadata 在 ctx 控制下写入 userID 的 key/value，仅保存已经通过应用校验的 JSON。
func (s *IdentityStore) PutMetadata(ctx context.Context, userID, key string, value json.RawMessage) error {
	return s.queries.PutUserMetadata(ctx, sqlcgen.PutUserMetadataParams{UserId: userID, Key: key, Value: value})
}

// DeleteMetadata 在 ctx 控制下删除 userID 的 key，重复删除成功。
func (s *IdentityStore) DeleteMetadata(ctx context.Context, userID, key string) error {
	return s.queries.DeleteUserMetadata(ctx, sqlcgen.DeleteUserMetadataParams{UserId: userID, Key: key})
}

// UserIncludingDeleted 在 ctx 控制下读取 id，包含软删除状态，不存在返回无行错误。
func (s *IdentityStore) UserIncludingDeleted(ctx context.Context, id string) (domain.User, error) {
	row, e := s.queries.UserIncludingDeleted(ctx, id)
	return s.licensedUser(ctx, row, e)
}

// TrashUser 在 ctx 控制的事务内标记 id 的用户及拥有的相册；force 决定立即删除状态。
func (s *IdentityStore) TrashUser(ctx context.Context, id string, force bool) (domain.User, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.User{}, e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	status := "deleted"
	if force {
		status = "removing"
	}
	row, e := q.TrashUser(ctx, sqlcgen.TrashUserParams{ID: id, Status: status})
	if e != nil {
		return domain.User{}, databaseError(e)
	}
	if e = q.SetOwnedAlbumsDeletedAt(ctx, sqlcgen.SetOwnedAlbumsDeletedAtParams{UserId: id, DeletedAt: row.DeletedAt}); e != nil {
		return domain.User{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.User{}, e
	}
	return s.licensedUser(ctx, row, nil)
}

// RestoreUser 在 ctx 控制的事务内恢复 id 的用户及拥有的相册，返回更新用户。
func (s *IdentityStore) RestoreUser(ctx context.Context, id string) (domain.User, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.User{}, e
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	row, e := q.RestoreUser(ctx, id)
	if e != nil {
		return domain.User{}, databaseError(e)
	}
	if e = q.SetOwnedAlbumsDeletedAt(ctx, sqlcgen.SetOwnedAlbumsDeletedAtParams{UserId: id}); e != nil {
		return domain.User{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.User{}, e
	}
	return s.licensedUser(ctx, row, nil)
}

// CalendarCounts 在 ctx 控制下查询 userID 的 query 区间，返回数据库中的每日数量。
func (s *IdentityStore) CalendarCounts(ctx context.Context, userID string, query domain.CalendarQuery) ([]domain.DayCount, error) {
	rows, e := s.queries.UserCalendarCounts(ctx, sqlcgen.UserCalendarCountsParams{UserID: userID, Taken: query.Taken, FromDate: query.From, UntilDate: query.Until})
	result := make([]domain.DayCount, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.DayCount{Date: r.Day, Count: r.Count})
	}
	return result, e
}

// UserStatistics 在 ctx 控制下查询 userID 的真实资产统计，query 保留可选过滤条件。
func (s *IdentityStore) UserStatistics(ctx context.Context, userID string, query domain.AssetStatisticsQuery) (domain.AssetStatistics, error) {
	r, e := s.queries.UserAssetStatistics(ctx, sqlcgen.UserAssetStatisticsParams{UserID: userID, Visibility: query.Visibility, Favorite: query.Favorite, Trashed: query.Trashed})
	return domain.AssetStatistics{Images: r.Images, Videos: r.Videos, Total: r.Total}, e
}
