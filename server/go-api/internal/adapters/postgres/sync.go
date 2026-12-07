package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// SyncStore 只操作原检查点/审计表，批量查询由 sqlc 固定，不启动迁移或清理历史审计。
type SyncStore struct {
	pool *pgxpool.Pool
	q    *sqlcgen.Queries
}

// NewSyncStore 为 pool 构造同步适配器，连接池生命周期仍由装配层拥有。
func NewSyncStore(pool *pgxpool.Pool) *SyncStore { return &SyncStore{pool: pool, q: sqlcgen.New(pool)} }

// SyncAcks 在 ctx 下读取 sessionID 的真实确认，不排序或改写原 ack 字符串。
func (s *SyncStore) SyncAcks(ctx context.Context, sessionID string) ([]domain.SyncAck, error) {
	rows, e := s.q.SyncAcks(ctx, sessionID)
	result := make([]domain.SyncAck, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.SyncAck{Type: row.Type, Ack: row.Ack})
	}
	return result, e
}

// SetSyncAcks 在 ctx 下原子写入 sessionID 的 acks，空值保留原 insert([]) 失败，不执行非法 SQL。
func (s *SyncStore) SetSyncAcks(ctx context.Context, sessionID string, acks []domain.SyncAck) error {
	if len(acks) == 0 {
		return errors.New("empty synchronization acknowledgements")
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := sqlcgen.New(tx)
	for _, ack := range acks {
		if e = q.SetSyncAck(ctx, sqlcgen.SetSyncAckParams{SessionId: sessionID, Type: ack.Type, Ack: ack.Ack}); e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}

// DeleteSyncAcks 在 ctx 下删除 sessionID 的 types；空数组保留原空 IN 的失败，nil 表示全部。
func (s *SyncStore) DeleteSyncAcks(ctx context.Context, sessionID string, types []string) error {
	if types != nil && len(types) == 0 {
		return errors.New("empty synchronization types")
	}
	return s.q.DeleteSyncAcks(ctx, sqlcgen.DeleteSyncAcksParams{SessionId: sessionID, Types: types})
}

// ResetSync 在 ctx 下原子清除 sessionID 的检查点和 pending 标记；失败回滚，不触及其他会话。
func (s *SyncStore) ResetSync(ctx context.Context, sessionID string) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := sqlcgen.New(tx)
	if e = q.ClearSyncPending(ctx, sessionID); e != nil {
		return e
	}
	if e = q.DeleteSyncAcks(ctx, sqlcgen.DeleteSyncAcksParams{SessionId: sessionID}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// SyncPending 在 ctx 下重新读取 sessionID 的状态，缺失会话不当作已完成重置。
func (s *SyncStore) SyncPending(ctx context.Context, sessionID string) (bool, error) {
	return s.q.SyncPending(ctx, sessionID)
}

// SyncNow 在 ctx 下使用原数据库函数生成窗口上界，避免 API 主机时钟代替审计时钟。
func (s *SyncStore) SyncNow(ctx context.Context) (string, error) { return s.q.SyncNow(ctx) }

// SyncAssets 在 ctx 下为 userID 读取 nowID/after 范围的下一批，保留 locked/trashed/offline 和指纹选择原貌。
func (s *SyncStore) SyncAssets(ctx context.Context, userID, nowID string, after *string) ([]domain.SyncAsset, error) {
	rows, e := s.q.SyncAssets(ctx, sqlcgen.SyncAssetsParams{UserID: userID, NowID: nowID, AfterID: after})
	result := make([]domain.SyncAsset, 0, len(rows))
	for _, row := range rows {
		asset := domain.AssetDetail{ID: row.ID, OwnerID: row.OwnerId, Type: row.Type, OriginalName: row.OriginalFileName, CreatedAt: row.CreatedAt, FileCreatedAt: row.FileCreatedAt, FileModifiedAt: row.FileModifiedAt, LocalDateTime: row.LocalDateTime, DeletedAt: row.DeletedAt, Favorite: row.IsFavorite, Visibility: string(row.Visibility), Duration: row.Duration, LibraryID: row.LibraryId, LivePhotoVideoID: row.LivePhotoVideoId, Width: row.Width, Height: row.Height, Edited: row.IsEdited, Hash: row.SyncChecksum, Thumbhash: row.Thumbhash}
		result = append(result, domain.SyncAsset{Asset: asset, StackID: row.StackId, UpdateID: row.UpdateId})
	}
	return result, e
}

// SyncAssetDeletes 在 ctx 下读取 userID 的原审计记录，不扫描当前状态来伪造删除事件。
func (s *SyncStore) SyncAssetDeletes(ctx context.Context, userID, nowID string, after *string) ([]domain.SyncAssetDelete, error) {
	rows, e := s.q.SyncAssetDeletes(ctx, sqlcgen.SyncAssetDeletesParams{UserID: userID, NowID: nowID, AfterID: after})
	result := make([]domain.SyncAssetDelete, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.SyncAssetDelete{AssetID: row.AssetId, UpdateID: row.ID})
	}
	return result, e
}

// SyncEXIFs 在 ctx 下只查询 userID 资产的 nowID/after 范围；日期是原生列，不经过详情的 JSON 文本投影。
func (s *SyncStore) SyncEXIFs(ctx context.Context, userID, nowID string, after *string) ([]domain.SyncEXIF, error) {
	rows, e := s.q.SyncEXIFs(ctx, sqlcgen.SyncEXIFsParams{UserID: userID, NowID: nowID, AfterID: after})
	result := make([]domain.SyncEXIF, 0, len(rows))
	for _, row := range rows {
		value := domain.AssetEXIF{Make: row.Make, Model: row.Model, Width: row.ExifImageWidth, Height: row.ExifImageHeight, Size: row.FileSizeInByte, Orientation: row.Orientation, TimeZone: row.TimeZone, LensModel: row.LensModel, FNumber: row.FNumber, FocalLength: row.FocalLength, ISO: row.Iso, ExposureTime: row.ExposureTime, Latitude: row.Latitude, Longitude: row.Longitude, City: row.City, State: row.State, Country: row.Country, Description: row.Description, ProjectionType: row.ProjectionType, Rating: row.Rating}
		result = append(result, domain.SyncEXIF{AssetID: row.AssetId, UpdateID: row.UpdateId, Value: value, OriginalAt: row.DateTimeOriginal, ModifiedAt: row.ModifyDate, ProfileDescription: row.ProfileDescription, FPS: row.Fps})
	}
	return result, e
}

// SyncUsers 在 ctx 下返回 nowID/after 范围的真实用户；authOnly 的私有字段查询严格限制 userID。
func (s *SyncStore) SyncUsers(ctx context.Context, userID, nowID string, after *string, authOnly bool) ([]domain.SyncUser, error) {
	result := []domain.SyncUser{}
	if authOnly {
		rows, e := s.q.SyncAuthUser(ctx, sqlcgen.SyncAuthUserParams{UserID: userID, NowID: nowID, AfterID: after})
		for _, row := range rows {
			result = append(result, domain.SyncUser{UpdateID: row.UpdateId, User: domain.User{ID: row.ID, Name: row.Name, Email: row.Email, AvatarColor: row.AvatarColor, DeletedAt: row.DeletedAt, ProfileImagePath: row.ProfileImagePath, ProfileChangedAt: row.ProfileChangedAt, IsAdmin: row.IsAdmin, PIN: row.PinCode, OAuthID: row.OauthId, StorageLabel: row.StorageLabel, QuotaSize: row.QuotaSizeInBytes, QuotaUsage: row.QuotaUsageInBytes}})
		}
		return result, e
	}
	rows, e := s.q.SyncPublicUsers(ctx, sqlcgen.SyncPublicUsersParams{NowID: nowID, AfterID: after})
	for _, row := range rows {
		result = append(result, domain.SyncUser{UpdateID: row.UpdateId, User: domain.User{ID: row.ID, Name: row.Name, Email: row.Email, AvatarColor: row.AvatarColor, DeletedAt: row.DeletedAt, ProfileImagePath: row.ProfileImagePath, ProfileChangedAt: row.ProfileChangedAt}})
	}
	return result, e
}

// SyncUserDeletes 在 ctx 下返回 nowID/after 范围的原公开用户审计，不将其误限定为本人删除。
func (s *SyncStore) SyncUserDeletes(ctx context.Context, nowID string, after *string) ([]domain.SyncUserDelete, error) {
	rows, e := s.q.SyncUserDeletes(ctx, sqlcgen.SyncUserDeletesParams{NowID: nowID, AfterID: after})
	result := make([]domain.SyncUserDelete, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.SyncUserDelete{UserID: row.UserId, UpdateID: row.ID})
	}
	return result, e
}

var _ ports.SyncStore = (*SyncStore)(nil)
