package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// IdentityStore 通过 sqlc 查询实现身份持久化；连接池归装配层所有，适配器不自行关闭。
type IdentityStore struct {
	pool    *pgxpool.Pool
	queries *sqlcgen.Queries
}

// NewIdentityStore 为 pool 建立无额外副作用的适配器，返回可供多个请求并发使用的实例。
func NewIdentityStore(pool *pgxpool.Pool) *IdentityStore {
	return &IdentityStore{pool: pool, queries: sqlcgen.New(pool)}
}

// databaseError 将 err 的无行状态统一为端口错误；其他错误保留供传输层返回通用错误。
func databaseError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.ErrNotFound
	}
	return err
}

// userModel 把 row 的数据库类型转换为独立领域值；不把生成模型泄漏到应用层。
func userModel(row sqlcgen.User) domain.User {
	return domain.User{ID: row.ID, Email: row.Email, Name: row.Name, ClusterGroupID: row.ClusterGroupId, ProfileImagePath: row.ProfileImagePath, Status: row.Status, Password: row.Password, PIN: row.PinCode, StorageLabel: row.StorageLabel, AvatarColor: row.AvatarColor, OAuthID: row.OauthId, IsAdmin: row.IsAdmin, ShouldChangePassword: row.ShouldChangePassword, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, ProfileChangedAt: row.ProfileChangedAt, DeletedAt: row.DeletedAt, QuotaSize: row.QuotaSizeInBytes, QuotaUsage: row.QuotaUsageInBytes}
}

// sessionModel 把 row 转成不含 token 摘要的领域会话。
func sessionModel(row sqlcgen.Session) domain.Session {
	return domain.Session{ID: row.ID, UserID: row.UserId, DeviceOS: row.DeviceOS, DeviceType: row.DeviceType, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, ExpiresAt: row.ExpiresAt, PINExpiresAt: row.PinExpiresAt, AppVersion: row.AppVersion, PendingSyncReset: row.IsPendingSyncReset}
}

// keyModel 把 row 转成不含密钥摘要的领域元数据。
func keyModel(row sqlcgen.ApiKey) domain.APIKey {
	return domain.APIKey{ID: row.ID, UserID: row.UserId, Name: row.Name, Permissions: row.Permissions, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

// HasAdmin 使用 ctx 查询未删除的管理员是否存在，不改变数据库。
func (s *IdentityStore) HasAdmin(ctx context.Context) (bool, error) { return s.queries.HasAdmin(ctx) }

// CreateUser 在 ctx 控制的事务中写入 user；firstAdmin 同时锁定并检查管理员唯一首次注册。
// 返回持久化领域用户；任何失败均回滚用户与群组，不执行迁移。
func (s *IdentityStore) CreateUser(ctx context.Context, user domain.NewUser, firstAdmin bool) (domain.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	if firstAdmin {
		if err = q.LockAdminRegistration(ctx); err != nil {
			return domain.User{}, err
		}
		exists, err := q.HasAdmin(ctx)
		if err != nil {
			return domain.User{}, err
		}
		if exists {
			// HTTP外层已通过空库setup门禁；此处代表并发写入冲突，原INSERT唯一约束走控制器500。
			// 保留事务锁和回滚，不为复现原错误去创建无主群组或放宽管理员唯一性。
			return domain.User{}, errors.New("administrator registration conflicted after setup guard")
		}
	} else {
		exists, err := q.HasAdmin(ctx)
		if err != nil {
			return domain.User{}, err
		}
		if !exists {
			return domain.User{}, &domain.Fault{Kind: domain.Invalid, Message: "The first registered account must the administrator."}
		}
	}
	row, err := q.CreateUser(ctx, sqlcgen.CreateUserParams{AvatarColor: user.AvatarColor, Email: user.Email, Password: user.Password, Name: user.Name, IsAdmin: user.Admin, ShouldChangePassword: user.ShouldChangePassword, QuotaSize: user.QuotaSize, StorageLabel: user.StorageLabel})
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return domain.User{}, &domain.Fault{Kind: domain.Invalid, Message: "Email is not available"}
		}
		return domain.User{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	return s.licensedUser(ctx, row, nil)
}

// UserByEmail 使用 ctx 查找精确 email 的有效用户，不存在时返回 ErrNotFound。
func (s *IdentityStore) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	r, e := s.queries.FindUserByEmail(ctx, email)
	return s.licensedUser(ctx, r, e)
}

// UserByID 使用 ctx 查找有效 id，不存在时返回 ErrNotFound。
func (s *IdentityStore) UserByID(ctx context.Context, id string) (domain.User, error) {
	r, e := s.queries.FindUserByID(ctx, id)
	return s.licensedUser(ctx, r, e)
}

// ListUsers 使用 ctx 读取有效用户；返回非 nil 列表，不向传输层暴露生成模型。
func (s *IdentityStore) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.queries.ListUsers(ctx)
	result := make([]domain.User, 0, len(rows))
	for _, r := range rows {
		user, e := s.licensedUser(ctx, r, nil)
		if e != nil {
			return nil, e
		}
		result = append(result, user)
	}
	return result, err
}

// UpdateUser 以 ctx 为 id 应用 patch，nil 字段保持原值，返回更新用户或 ErrNotFound。
func (s *IdentityStore) UpdateUser(ctx context.Context, id string, patch domain.UserPatch) (domain.User, error) {
	r, e := s.queries.UpdateUserProfile(ctx, sqlcgen.UpdateUserProfileParams{ID: id, Name: patch.Name, Email: patch.Email, Password: patch.Password, ShouldChangePassword: patch.ShouldChangePassword, AvatarColor: patch.AvatarColor, SetAvatarColor: patch.SetAvatarColor, IsAdmin: patch.Admin, Pin: patch.PIN, SetPin: patch.SetPIN, StorageLabel: patch.StorageLabel, SetStorageLabel: patch.SetStorageLabel, Quota: patch.QuotaSize, SetQuota: patch.SetQuota, SyncQuotaUsage: patch.SyncQuotaUsage})
	return s.licensedUser(ctx, r, e)
}

// CreateSession 使用 ctx 为 userID 写入 hash 和设备描述，返回不含原始 token 的会话。
func (s *IdentityStore) CreateSession(ctx context.Context, userID string, hash []byte, deviceOS, deviceType string) (domain.Session, error) {
	r, e := s.queries.CreateSession(ctx, sqlcgen.CreateSessionParams{UserId: userID, Token: hash, DeviceOS: deviceOS, DeviceType: deviceType})
	return sessionModel(r), e
}

// SessionByHash 使用 ctx 查找未到期 hash，未找到或已到期均返回 ErrNotFound。
func (s *IdentityStore) SessionByHash(ctx context.Context, hash []byte) (domain.Session, error) {
	r, e := s.queries.FindSessionByHash(ctx, hash)
	return sessionModel(r), databaseError(e)
}

// DeleteSession 使用 ctx 删除精确 id，删除已不存在的会话也返回成功。
func (s *IdentityStore) DeleteSession(ctx context.Context, id string) error {
	return s.queries.DeleteSession(ctx, id)
}

// InvalidateOtherSessions 使用 ctx 删除 userID 的其他会话，保留 currentID。
func (s *IdentityStore) InvalidateOtherSessions(ctx context.Context, userID, currentID string) error {
	return s.queries.InvalidateOtherSessions(ctx, sqlcgen.InvalidateOtherSessionsParams{UserID: userID, SessionID: currentID})
}

// UserMetadata 使用 ctx 读取 userID 的键和值，值只在业务边界进一步解析。
func (s *IdentityStore) UserMetadata(ctx context.Context, userID string) ([]domain.Metadata, error) {
	rows, e := s.queries.ListUserMetadata(ctx, userID)
	result := make([]domain.Metadata, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.Metadata{Key: r.Key, Value: r.Value})
	}
	return result, e
}

// APIKeyByHash 使用 ctx 查找 hash 对应元数据，不返回密钥摘要。
func (s *IdentityStore) APIKeyByHash(ctx context.Context, hash []byte) (domain.APIKey, error) {
	r, e := s.queries.FindAPIKeyByHash(ctx, hash)
	return keyModel(r), databaseError(e)
}

// APIKeys 使用 ctx 返回 userID 的全部密钥元数据，空结果为非 nil 列表。
func (s *IdentityStore) APIKeys(ctx context.Context, userID string) ([]domain.APIKey, error) {
	rows, e := s.queries.ListAPIKeys(ctx, userID)
	result := make([]domain.APIKey, 0, len(rows))
	for _, r := range rows {
		result = append(result, keyModel(r))
	}
	return result, e
}

// APIKey 使用 ctx 限定 userID 查询 id，跨账号与不存在统一为 ErrNotFound。
func (s *IdentityStore) APIKey(ctx context.Context, userID, id string) (domain.APIKey, error) {
	r, e := s.queries.FindAPIKey(ctx, sqlcgen.FindAPIKeyParams{ID: id, UserId: userID})
	return keyModel(r), databaseError(e)
}

// CreateAPIKey 使用 ctx 写入 userID、name、hash 与 permissions，返回无凭据元数据。
func (s *IdentityStore) CreateAPIKey(ctx context.Context, userID, name string, hash []byte, permissions []string) (domain.APIKey, error) {
	r, e := s.queries.CreateAPIKey(ctx, sqlcgen.CreateAPIKeyParams{UserId: userID, Name: name, Key: hash, Permissions: permissions})
	return keyModel(r), e
}

// UpdateAPIKey 使用 ctx 在 userID 范围更新 id；patch 中 nil 字段不修改，跨账号返回 ErrNotFound。
func (s *IdentityStore) UpdateAPIKey(ctx context.Context, userID, id string, patch domain.APIKeyPatch) (domain.APIKey, error) {
	r, e := s.queries.UpdateAPIKey(ctx, sqlcgen.UpdateAPIKeyParams{ID: id, UserID: userID, Name: patch.Name, Key: patch.Hash, Permissions: patch.Permissions})
	return keyModel(r), databaseError(e)
}

// DeleteAPIKey 使用 ctx 仅删除 userID 拥有的 id，返回是否真正删除一行。
func (s *IdentityStore) DeleteAPIKey(ctx context.Context, userID, id string) (bool, error) {
	n, e := s.queries.DeleteAPIKey(ctx, sqlcgen.DeleteAPIKeyParams{ID: id, UserId: userID})
	return n == 1, e
}

var _ ports.IdentityStore = (*IdentityStore)(nil)

// ChangePassword 在 ctx 控制的事务中保存 userID 的 passwordHash 并删除其他会话，currentID 保持有效。
// 返回更新用户；任何一步失败都回滚，防止密码已变而旧会话仍未撤销。
func (s *IdentityStore) ChangePassword(ctx context.Context, userID, passwordHash, currentID string) (domain.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	no := false
	row, err := q.UpdateUserProfile(ctx, sqlcgen.UpdateUserProfileParams{ID: userID, Password: &passwordHash, ShouldChangePassword: &no})
	if err != nil {
		return domain.User{}, databaseError(err)
	}
	if err = q.InvalidateOtherSessions(ctx, sqlcgen.InvalidateOtherSessionsParams{UserID: userID, SessionID: currentID}); err != nil {
		return domain.User{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	return s.licensedUser(ctx, row, nil)
}
