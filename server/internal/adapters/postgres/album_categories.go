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

// 读写均按当前账号可见的分组存储名检查。改名、移出原组、删除或失去权限后不展示旧标题。
const albumHeadingMembers = `WITH members AS (
 SELECT a.id::text AS k, trim(a."customGroupName") AS grp
 FROM album a JOIN album_user u ON u."albumId"=a.id
 WHERE u."userId"=$1 AND a."deletedAt" IS NULL
 UNION ALL
 SELECT 'smart:'||p.id::text,trim(f.name)
 FROM fork_search_preset p JOIN fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId"
 WHERE p."userId"=$1
)`

// AlbumCategoryState 在 ctx 下读取 userID 的个人目录，不宣称跨查询事务快照。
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
	err = s.pool.QueryRow(ctx, albumHeadingMembers+`
 SELECT ARRAY(SELECT substr(key,length('fork-timeline:')+1) FROM user_metadata
              WHERE "userId"=$1 AND key LIKE 'fork-timeline:%' ORDER BY key),
 (SELECT jsonb_object_agg(m.k,u.value->>'heading')
  FROM user_metadata u JOIN members m ON u.key='fork-album-heading:'||m.k AND u.value->>'groupName'=m.grp
  WHERE u."userId"=$1 AND u.key LIKE 'fork-album-heading:%' AND m.grp<>'' AND u.value->>'heading'<>'')`,
		userID).Scan(&state.TimelineExclusions, &state.Headings)
	return state, err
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

// 每个相簿独立写入，避免不同标签页同时设置时覆盖整份列表。
func (s *MediaStore) SetTimelineExclusion(ctx context.Context, user, key string, enabled bool) (bool, error) {
	if !enabled {
		_, err := s.pool.Exec(ctx, `DELETE FROM user_metadata WHERE "userId"=$1 AND key='fork-timeline:'||$2::text`, user, key)
		return true, err
	}
	res, err := s.pool.Exec(ctx, `INSERT INTO user_metadata("userId",key,value)
 SELECT $1,'fork-timeline:'||$2::text,'true'::jsonb
 WHERE EXISTS(SELECT 1 FROM album a JOIN album_user u ON u."albumId"=a.id WHERE u."userId"=$1 AND a."deletedAt" IS NULL AND a.id::text=$2)
 OR EXISTS(SELECT 1 FROM fork_search_preset p WHERE p."userId"=$1 AND 'smart:'||p.id::text=$2)
 ON CONFLICT ("userId",key) DO UPDATE SET value=excluded.value`, user, key)
	return res.RowsAffected() > 0, err
}

// 一个语句内核对全批归属并写入，只覆盖选中的个人记录。清除不存在的标题也可成功。
func (s *MediaStore) SetAlbumHeading(ctx context.Context, user, group string, keys []string, heading string) (bool, error) {
	const validation = albumHeadingMembers + `, selected AS (
  SELECT 'fork-album-heading:'||k AS key FROM members WHERE grp=$2 AND grp<>'' AND k=ANY($3::text[])
 ), valid AS (SELECT count(*)=cardinality($3::text[]) AND count(*)>0 AS ok FROM selected)`
	var ok bool
	err := s.pool.QueryRow(ctx, validation+`,
 cleared AS (
  DELETE FROM user_metadata WHERE "userId"=$1 AND $4::text='' AND (SELECT ok FROM valid)
   AND key IN (SELECT key FROM selected)
 ), saved AS (
  INSERT INTO user_metadata("userId",key,value)
  SELECT $1,key,jsonb_build_object('groupName',$2::text,'heading',$4::text) FROM selected
  WHERE $4<>'' AND (SELECT ok FROM valid) ORDER BY key
  ON CONFLICT ("userId",key) DO UPDATE SET value=excluded.value
 ) SELECT ok FROM valid`, user, group, keys, heading).Scan(&ok)
	return ok, err
}
