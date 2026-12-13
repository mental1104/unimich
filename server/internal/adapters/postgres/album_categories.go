package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// AlbumCategoryState 在 ctx 下读取 userID 的两份原投影，不宣称跨查询事务快照。
func (s *MediaStore) AlbumCategoryState(ctx context.Context, userID string) (domain.AlbumCategoryState, error) {
	state := domain.AlbumCategoryState{Categories: []domain.AlbumCategory{}, Groups: []domain.AlbumCategoryGroup{}}
	categories, e := s.q.AlbumCategories(ctx, userID)
	if e != nil {
		return state, e
	}
	for _, r := range categories {
		state.Categories = append(state.Categories, domain.AlbumCategory{ID: r.ID, Name: r.Name})
	}
	groups, e := s.q.AlbumCategoryGroups(ctx, userID)
	if e != nil {
		return state, e
	}
	for _, r := range groups {
		state.Groups = append(state.Groups, domain.AlbumCategoryGroup{GroupName: r.GroupName, CategoryID: r.CategoryId})
	}
	rows, err := s.q.AlbumGroupDirectory(ctx, userID)
	if err != nil {
		return state, err
	}
	for _, r := range rows {
		if r.Label != r.StorageKey {
			if state.Labels == nil {
				state.Labels = map[string]string{}
			}
			state.Labels[r.StorageKey] = r.Label
		}
	}
	return state, nil
}

// SaveAlbumCategory 在 ctx 下为 userID 新建或改名 id/name，仅转换原唯一冲突与不存在错误。
func (s *MediaStore) SaveAlbumCategory(ctx context.Context, userID, id, name string) (domain.AlbumCategory, error) {
	if id == "" {
		r, e := s.q.CreateAlbumCategory(ctx, sqlcgen.CreateAlbumCategoryParams{UserId: userID, Name: name})
		if errors.Is(e, pgx.ErrNoRows) {
			e = ports.ErrAlbumCategoryConflict
		}
		return domain.AlbumCategory{ID: r.ID, Name: r.Name}, e
	}
	r, e := s.q.RenameAlbumCategory(ctx, sqlcgen.RenameAlbumCategoryParams{UserId: userID, ID: id, Name: name})
	var pg *pgconn.PgError
	if errors.As(e, &pg) && pg.Code == "23505" {
		e = ports.ErrAlbumCategoryConflict
	} else {
		e = databaseError(e)
	}
	return domain.AlbumCategory{ID: r.ID, Name: r.Name}, e
}

// DeleteAlbumCategory 在 ctx 下删除 userID/id，原 FK 只移除映射而不触碰相簿。
func (s *MediaStore) DeleteAlbumCategory(ctx context.Context, userID, id string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, err = q.LockSearchPresetOwner(ctx, userID); err != nil {
		return false, err
	}
	rows, err := q.AlbumGroupDirectory(ctx, userID)
	if err != nil {
		return false, err
	}
	defaults := map[string]bool{}
	for _, r := range rows {
		if r.CategoryID == "" {
			defaults[r.Label] = true
		}
	}
	for _, r := range rows {
		if r.CategoryID == id && defaults[r.Label] {
			return false, ports.ErrAlbumCategoryConflict
		}
	}
	n, e := q.DeleteAlbumCategory(ctx, sqlcgen.DeleteAlbumCategoryParams{UserId: userID, ID: id})
	if e != nil {
		return false, e
	}
	return n == 1, tx.Commit(ctx)
}

// AssignAlbumCategory 在 ctx 下先确认 userID 对 groupName 可见，再锁 categoryID 并写映射；nil 删除映射。
func (s *MediaStore) AssignAlbumCategory(ctx context.Context, userID, groupName string, categoryID *string, displayName *string) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, e = q.LockSearchPresetOwner(ctx, userID); e != nil {
		return false, e
	}
	visible, e := q.VisibleAlbumGroup(ctx, sqlcgen.VisibleAlbumGroupParams{UserId: userID, CustomGroupName: &groupName})
	if e != nil || !visible {
		return false, e
	}
	if groupName != "" {
		rows, err := q.AlbumGroupDirectory(ctx, userID)
		if err != nil {
			return false, err
		}
		dest, label, folder := "", groupName, ""
		if categoryID != nil {
			dest = *categoryID
		}
		for _, r := range rows {
			if r.StorageKey == groupName {
				folder = r.FolderID
				label = r.Label
			}
		}
		if displayName != nil {
			label = *displayName
		}
		for _, r := range rows {
			if r.StorageKey != groupName && r.CategoryID == dest && r.Label == label {
				return false, ports.ErrAlbumCategoryConflict
			}
		}
		if displayName != nil {
			if folder == "" {
				return false, nil
			}
			key := "fork-album-group-label:" + folder
			value, err := json.Marshal(map[string]string{"name": groupName, "label": label})
			if err != nil {
				return false, err
			}
			if err = q.PutUserMetadata(ctx, sqlcgen.PutUserMetadataParams{UserId: userID, Key: key, Value: value}); err != nil {
				return false, err
			}
		}
	}
	if categoryID == nil {
		e = q.ClearAlbumCategoryGroup(ctx, sqlcgen.ClearAlbumCategoryGroupParams{UserId: userID, GroupName: groupName})
	} else {
		if _, e = q.LockAlbumCategory(ctx, sqlcgen.LockAlbumCategoryParams{UserId: userID, ID: *categoryID}); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return false, nil
			}
			return false, e
		}
		e = q.AssignAlbumCategoryGroup(ctx, sqlcgen.AssignAlbumCategoryGroupParams{UserId: userID, GroupName: groupName, CategoryId: *categoryID})
	}
	if e != nil {
		return false, e
	}
	if e = tx.Commit(ctx); e != nil {
		return false, e
	}
	return true, nil
}
