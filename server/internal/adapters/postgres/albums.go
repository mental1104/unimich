package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// AlbumStore 通过同一个受控连接池实现相册持久化，连接生命周期仍归装配层所有。
type AlbumStore struct {
	pool *pgxpool.Pool
	q    *sqlcgen.Queries
}

// NewAlbumStore 为 pool 构建相册适配器，不执行迁移或发起额外连接。
func NewAlbumStore(pool *pgxpool.Pool) *AlbumStore {
	return &AlbumStore{pool: pool, q: sqlcgen.New(pool)}
}

// albumModel 将 row 转为领域相册，不向应用层泄漏数据库生成类型。
func albumModel(row sqlcgen.Album) domain.Album {
	return domain.Album{ID: row.ID, Name: row.AlbumName, Description: row.Description, GroupName: row.CustomGroupName, ThumbnailID: row.AlbumThumbnailAssetId, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Order: row.Order, ActivityEnabled: row.IsActivityEnabled}
}

// tagModel 将 row 转为不含账号凭据的标签领域值。
func tagModel(row sqlcgen.Tag) domain.Tag {
	return domain.Tag{ID: row.ID, Value: row.Value, ParentID: row.ParentId, Color: row.Color, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

// ActiveAlbumUsers 使用 ctx 返回 ids 中有效用户，不存在的 ID 不进入结果。
func (s *AlbumStore) ActiveAlbumUsers(ctx context.Context, ids []string) ([]string, error) {
	return s.q.ActiveAlbumUsers(ctx, ids)
}

// AlbumDefaultOrder 使用 ctx 查询 userID 的实际排序偏好，不写 metadata。
func (s *AlbumStore) AlbumDefaultOrder(ctx context.Context, userID string) (string, error) {
	return s.q.AlbumDefaultOrder(ctx, userID)
}

// AlbumRole 使用 ctx 查询 userID 在 albumID 的角色，越权与不存在统一为无行错误。
func (s *AlbumStore) AlbumRole(ctx context.Context, albumID, userID string) (string, error) {
	role, e := s.q.AlbumRole(ctx, sqlcgen.AlbumRoleParams{AlbumId: albumID, UserId: userID})
	return role, databaseError(e)
}

// AlbumView 使用 ctx 加载 id 的真实聚合数据，actorID 参与成员排序，tags/contributors 控制可选加载。
func (s *AlbumStore) AlbumView(ctx context.Context, id, actorID string, tags, contributors bool) (domain.AlbumView, error) {
	row, e := s.q.GetAlbum(ctx, id)
	if e != nil {
		return domain.AlbumView{}, databaseError(e)
	}
	result := domain.AlbumView{Album: albumModel(row), Members: []domain.AlbumMember{}}
	members, e := s.q.AlbumMembers(ctx, sqlcgen.AlbumMembersParams{AlbumID: id, ActorID: actorID})
	if e != nil {
		return result, e
	}
	for _, m := range members {
		result.Members = append(result.Members, domain.AlbumMember{Role: m.Role, User: domain.User{ID: m.ID, Email: m.Email, Name: m.Name, ProfileImagePath: m.ProfileImagePath, AvatarColor: m.AvatarColor, ProfileChangedAt: m.ProfileChangedAt, ProfileChangedText: m.ProfileChangedText}})
	}
	result.HasSharedLink, e = s.q.AlbumHasSharedLink(ctx, &id)
	if e != nil {
		return result, e
	}
	meta, e := s.q.AlbumMetadata(ctx, id)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return result, e
	}
	if e == nil {
		result.Metadata = domain.AlbumMetadata{Count: meta.Count, Start: &meta.StartDate, End: &meta.EndDate, LastModified: &meta.LastModified}
	}
	if tags {
		rows, e := s.q.AlbumTags(ctx, id)
		if e != nil {
			return result, e
		}
		result.Tags = make([]domain.Tag, 0, len(rows))
		for _, t := range rows {
			result.Tags = append(result.Tags, tagModel(t))
		}
	}
	if contributors && (len(result.Members) > 1 || result.HasSharedLink) {
		rows, e := s.q.AlbumContributors(ctx, id)
		if e != nil {
			return result, e
		}
		result.Contributors = make([]domain.AlbumContributor, 0, len(rows))
		for _, c := range rows {
			result.Contributors = append(result.Contributors, domain.AlbumContributor{UserID: c.OwnerId, Count: c.Count})
		}
	}
	return result, nil
}

// Albums 在 ctx 控制下按 userID 和 query 读取可见相册，空结果是非 nil 列表。
func (s *AlbumStore) Albums(ctx context.Context, userID string, query domain.AlbumQuery) ([]domain.Album, error) {
	rows, e := s.q.ListAlbums(ctx, sqlcgen.ListAlbumsParams{UserID: userID, ID: query.ID, Name: query.Name, AssetID: query.AssetID, Owned: query.Owned, Shared: query.Shared})
	result := make([]domain.Album, 0, len(rows))
	for _, row := range rows {
		result = append(result, albumModel(row))
	}
	return result, e
}

// CreateAlbum 在 ctx 控制的事务内创建 input 的相册及引用，任何失败回滚，不遗留半成品。
func (s *AlbumStore) CreateAlbum(ctx context.Context, input domain.AlbumCreate) (string, error) {
	owner := false
	for _, m := range input.Members {
		owner = owner || m.Role == "owner"
	}
	if !owner {
		return "", errors.New("album must have an owner")
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return "", e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	var thumbnail *string
	if len(input.AssetIDs) > 0 {
		thumbnail = &input.AssetIDs[0]
	}
	id, e := q.CreateAlbum(ctx, sqlcgen.CreateAlbumParams{AlbumName: input.Name, Description: input.Description, Order: input.Order, AlbumThumbnailAssetId: thumbnail})
	if e != nil {
		return "", e
	}
	for _, member := range input.Members {
		if e = q.InsertAlbumMember(ctx, sqlcgen.InsertAlbumMemberParams{AlbumId: id, UserId: member.UserID, Role: sqlcgen.AlbumUserRoleEnum(member.Role)}); e != nil {
			return "", e
		}
	}
	if len(input.AssetIDs) > 0 {
		if e = q.InsertAlbumAssets(ctx, sqlcgen.InsertAlbumAssetsParams{AlbumID: id, Ids: input.AssetIDs}); e != nil {
			return "", e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return "", e
	}
	return id, nil
}

// UpdateAlbum 在 ctx 控制的事务内更新 id 的 patch；空标签列表只移除关系，不删除标签或资产。
func (s *AlbumStore) UpdateAlbum(ctx context.Context, id string, patch domain.AlbumPatch) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if patch.TagIDs != nil {
		if e = q.DeleteAlbumTags(ctx, id); e != nil {
			return e
		}
		if len(patch.TagIDs) > 0 {
			if e = q.InsertAlbumTags(ctx, sqlcgen.InsertAlbumTagsParams{Column1: id, Column2: patch.TagIDs}); e != nil {
				return e
			}
		}
	}
	if e = q.UpdateAlbum(ctx, sqlcgen.UpdateAlbumParams{ID: id, Name: patch.Name, SetDescription: patch.SetDescription, Description: patch.Description, SetGroup: patch.SetGroupName, GroupName: patch.GroupName, Thumbnail: patch.ThumbnailID, Activity: patch.ActivityEnabled, Ordering: patch.Order}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// DeleteAlbum 使用 ctx 删除精确 id，相册关系由原外键处理，原片和资产行不删除。
func (s *AlbumStore) DeleteAlbum(ctx context.Context, id string) error {
	return s.q.DeleteAlbum(ctx, id)
}

// RepairAlbumThumbnails 在 ctx 控制下执行原规则的派生引用修复，不处理原片。
func (s *AlbumStore) RepairAlbumThumbnails(ctx context.Context) error {
	return s.q.RepairAlbumThumbnails(ctx)
}

// ShareableAlbumAssets 使用 ctx 读取 userID 对 ids 的真实分享权限，不因 PIN 解锁扩大范围。
func (s *AlbumStore) ShareableAlbumAssets(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.ShareableAlbumAssets(ctx, sqlcgen.ShareableAlbumAssetsParams{UserID: userID, Ids: ids})
}

// AlbumAssetIDs 使用 ctx 读取 albumID 中与 ids 相交的关系，不读取文件内容。
func (s *AlbumStore) AlbumAssetIDs(ctx context.Context, albumID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.AlbumAssetIDs(ctx, sqlcgen.AlbumAssetIDsParams{AlbumID: albumID, Ids: ids})
}

// AddAlbumAssets 在 ctx 控制的事务中插入 albumID 的 ids 并更新封面；空输入不写入。
func (s *AlbumStore) AddAlbumAssets(ctx context.Context, albumID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if e = q.InsertAlbumAssets(ctx, sqlcgen.InsertAlbumAssetsParams{AlbumID: albumID, Ids: ids}); e != nil {
		return e
	}
	if e = q.TouchAlbumAssets(ctx, sqlcgen.TouchAlbumAssetsParams{AlbumID: albumID, FirstAssetID: ids[0]}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// RemoveAlbumAssets 使用 ctx 仅移除 albumID 的 ids 引用，空输入不写入。
func (s *AlbumStore) RemoveAlbumAssets(ctx context.Context, albumID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.q.RemoveAlbumAssets(ctx, sqlcgen.RemoveAlbumAssetsParams{AlbumID: albumID, Ids: ids})
}

// OwnedAlbumTags 使用 ctx 返回 userID 拥有的 ids，重复 ID 由数据库集合语义去重。
func (s *AlbumStore) OwnedAlbumTags(ctx context.Context, userID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	return s.q.OwnedAlbumTags(ctx, sqlcgen.OwnedAlbumTagsParams{UserID: userID, Ids: ids})
}

// AddAlbumMember 使用 ctx 将 member 加入 albumID，不隐式覆盖原有角色。
func (s *AlbumStore) AddAlbumMember(ctx context.Context, albumID string, member domain.AlbumMembership) error {
	return s.q.InsertAlbumMember(ctx, sqlcgen.InsertAlbumMemberParams{AlbumId: albumID, UserId: member.UserID, Role: sqlcgen.AlbumUserRoleEnum(member.Role)})
}

// UpdateAlbumMember 使用 ctx 修改 albumID 中 userID 的 role，不存在时保持原无操作语义。
func (s *AlbumStore) UpdateAlbumMember(ctx context.Context, albumID, userID, role string) error {
	return s.q.UpdateAlbumMember(ctx, sqlcgen.UpdateAlbumMemberParams{AlbumId: albumID, UserId: userID, Role: sqlcgen.AlbumUserRoleEnum(role)})
}

// DeleteAlbumMember 使用 ctx 删除 albumID 中 userID 的关系，不删除账号。
func (s *AlbumStore) DeleteAlbumMember(ctx context.Context, albumID, userID string) error {
	return s.q.DeleteAlbumMember(ctx, sqlcgen.DeleteAlbumMemberParams{AlbumId: albumID, UserId: userID})
}

var _ ports.AlbumStore = (*AlbumStore)(nil)

// AlbumMapMarkers 使用 ctx 读取 albumID 的实际坐标；SQL 已排除空坐标，异常行不伪造为零。
func (s *AlbumStore) AlbumMapMarkers(ctx context.Context, albumID string) ([]domain.MapMarker, error) {
	rows, e := s.q.AlbumMapMarkers(ctx, albumID)
	if e != nil {
		return nil, e
	}
	result := make([]domain.MapMarker, 0, len(rows))
	for _, row := range rows {
		if row.Latitude == nil || row.Longitude == nil {
			return nil, errors.New("incomplete map coordinates")
		}
		result = append(result, domain.MapMarker{ID: row.ID, Lat: *row.Latitude, Lon: *row.Longitude, City: row.City, State: row.State, Country: row.Country})
	}
	return result, nil
}

// AlbumViews 对权限、成员和资产统计使用同一只读快照，避免相册数增加时逐项往返。
func (s *AlbumStore) AlbumViews(ctx context.Context, userID string, query domain.AlbumQuery) ([]domain.AlbumView, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	snapshot := AlbumStore{q: sqlcgen.New(tx)}
	rows, err := snapshot.Albums(ctx, userID, query)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []domain.AlbumView{}, nil
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	members, err := snapshot.q.ListAlbumMembers(ctx, sqlcgen.ListAlbumMembersParams{Ids: ids, ActorID: userID})
	if err != nil {
		return nil, err
	}
	stats, err := snapshot.q.ListAlbumMetadata(ctx, ids)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return assembleAlbumViews(rows, members, stats), nil
}

func assembleAlbumViews(rows []domain.Album, members []sqlcgen.ListAlbumMembersRow, stats []sqlcgen.ListAlbumMetadataRow) []domain.AlbumView {
	views := make([]domain.AlbumView, len(rows))
	byID := make(map[string]*domain.AlbumView, len(rows))
	for i, row := range rows {
		views[i] = domain.AlbumView{Album: row, Members: []domain.AlbumMember{}}
		byID[row.ID] = &views[i]
	}
	for _, m := range members {
		v := byID[m.AlbumId]
		v.HasSharedLink = m.HasSharedLink
		v.Members = append(v.Members, domain.AlbumMember{Role: m.Role, User: domain.User{ID: m.ID, Email: m.Email, Name: m.Name, ProfileImagePath: m.ProfileImagePath, AvatarColor: m.AvatarColor, ProfileChangedAt: m.ProfileChangedAt, ProfileChangedText: m.ProfileChangedText}})
	}
	for _, meta := range stats {
		byID[meta.AlbumId].Metadata = domain.AlbumMetadata{Count: meta.Count, Start: &meta.StartDate, End: &meta.EndDate, LastModified: &meta.LastModified}
	}
	return views
}
