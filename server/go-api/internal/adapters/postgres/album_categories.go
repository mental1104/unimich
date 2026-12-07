package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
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
	n, e := s.q.DeleteAlbumCategory(ctx, sqlcgen.DeleteAlbumCategoryParams{UserId: userID, ID: id})
	return n == 1, e
}

// AssignAlbumCategory 在 ctx 下先确认 userID 对 groupName 可见，再锁 categoryID 并写映射；nil 删除映射。
func (s *MediaStore) AssignAlbumCategory(ctx context.Context, userID, groupName string, categoryID *string) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	visible, e := q.VisibleAlbumGroup(ctx, sqlcgen.VisibleAlbumGroupParams{UserId: userID, CustomGroupName: &groupName})
	if e != nil || !visible {
		return false, e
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
