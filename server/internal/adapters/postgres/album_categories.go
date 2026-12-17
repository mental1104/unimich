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
	"slices"
	"strings"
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

const headingOrderPrefix = "fork-album-heading-order:"

// 标题与顺序分别保存。共享权限或分组变化后，旧顺序不能暴露已不可见的标题。
const albumHeadingValues = albumHeadingMembers + `, headings AS (
 SELECT m.k, m.grp, u.value->>'heading' AS heading
 FROM user_metadata u JOIN members m ON u.key='fork-album-heading:'||m.k AND u.value->>'groupName'=m.grp
 WHERE u."userId"=$1 AND u.key LIKE 'fork-album-heading:%' AND m.grp<>'' AND u.value->>'heading'<>''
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
	var order string
	err = s.pool.QueryRow(ctx, albumHeadingValues+`
 SELECT ARRAY(SELECT substr(key,length('fork-timeline:')+1) FROM user_metadata
              WHERE "userId"=$1 AND key LIKE 'fork-timeline:%' ORDER BY key),
 (SELECT jsonb_object_agg(k,heading) FROM headings),
 (SELECT jsonb_object_agg(grp,titles) FROM (
    SELECT h.grp,jsonb_agg(h.heading ORDER BY p.pos) AS titles
    FROM (SELECT DISTINCT grp,heading FROM headings) h
    JOIN user_metadata u ON u."userId"=$1 AND u.key=$2::text||h.grp
    JOIN LATERAL jsonb_array_elements_text(CASE WHEN jsonb_typeof(u.value)='array' THEN u.value END) WITH ORDINALITY p(heading,pos) ON p.heading=h.heading
    GROUP BY h.grp
 ) orders),
 COALESCE((SELECT value->>'categoryOrder' FROM user_metadata WHERE "userId"=$1 AND key='fork-browse:albums'),'')`, userID, headingOrderPrefix).Scan(&state.TimelineExclusions, &state.Headings, &state.HeadingOrders, &order)
	if err == nil && order != "" {
		orderAlbumCategories(state.Categories, order)
	}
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
func writeAlbumHeading(ctx context.Context, tx pgx.Tx, user, group string, keys []string, heading string) (bool, error) {
	const validation = albumHeadingMembers + `, selected AS (
  SELECT 'fork-album-heading:'||k AS key FROM members WHERE grp=$2 AND grp<>'' AND k=ANY($3::text[])
 ), valid AS (SELECT count(*)=cardinality($3::text[]) AND count(*)>0 AS ok FROM selected)`
	var ok bool
	err := tx.QueryRow(ctx, validation+`,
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

// 仅替换本次提交的标题所占位置。首次排序的标题追加，已失效的标题不再保留。
func reorderHeadings(old, requested []string, counts map[string]int) ([]string, bool) {
	moving := make(map[string]bool, len(requested))
	for _, title := range requested {
		if counts[title] == 0 || moving[title] {
			return nil, false
		}
		moving[title] = true
	}
	order := make([]string, 0, len(old)+len(requested))
	for _, title := range old {
		if moving[title] {
			delete(moving, title)
			order = append(order, requested[0])
			requested = requested[1:]
		} else if counts[title] > 0 {
			order = append(order, title)
		}
	}
	return append(order, requested...), true
}

func (s *MediaStore) SetAlbumHeadingOrder(ctx context.Context, user, group string, headings []string) (bool, error) {
	if len(headings) < 2 {
		return false, nil
	}
	return s.editAlbumHeadings(ctx, user, group, nil, "", headings)
}

func (s *MediaStore) SetAlbumHeading(ctx context.Context, user, group string, keys []string, heading string) (bool, error) {
	return s.editAlbumHeadings(ctx, user, group, keys, heading, nil)
}

// 排序与标题变更共用目录写锁，避免两个请求各自保存过期顺序。拖动只写分组的个人顺序。
func (s *MediaStore) editAlbumHeadings(ctx context.Context, user, group string, keys []string, heading string, requested []string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, err = q.LockSearchPresetOwner(ctx, user); err != nil {
		return false, err
	}
	key := headingOrderPrefix + group
	var old []string
	var titles map[string]string
	err = tx.QueryRow(ctx, albumHeadingValues+`
 SELECT (SELECT value FROM user_metadata WHERE "userId"=$1 AND key=$3),
 (SELECT jsonb_object_agg(k,heading) FROM headings WHERE grp=$2)`, user, group, key).Scan(&old, &titles)
	if err != nil {
		return false, err
	}
	counts := make(map[string]int)
	for _, title := range titles {
		counts[title]++
	}
	var order []string
	if requested != nil {
		var valid bool
		if order, valid = reorderHeadings(old, requested, counts); !valid {
			return false, nil
		}
	} else {
		ok, err := writeAlbumHeading(ctx, tx, user, group, keys, heading)
		if err != nil || !ok {
			return false, err
		}
		// 整段更名沿用原位置，部分拆出时原段不动，合并时保留目标段的位置。
		from := titles[keys[0]]
		exists := counts[heading] > 0
		rename := heading != "" && !exists && counts[from] == len(keys)
		for _, k := range keys {
			rename = rename && titles[k] == from
			counts[titles[k]]--
		}
		for _, title := range old {
			if rename && title == from {
				order = append(order, heading)
			} else if counts[title] > 0 || (title == heading && exists) {
				order = append(order, title)
			}
		}
	}
	if !slices.Equal(old, order) {
		if len(order) == 0 {
			err = q.DeleteUserMetadata(ctx, sqlcgen.DeleteUserMetadataParams{UserId: user, Key: key})
		} else {
			value, e := json.Marshal(order)
			if e != nil {
				return false, e
			}
			err = q.PutUserMetadata(ctx, sqlcgen.PutUserMetadataParams{UserId: user, Key: key, Value: value})
		}
		if err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

// 只排序当前账号仍可见的分区，新增分区保留查询顺序并排在末尾。
func orderAlbumCategories(categories []domain.AlbumCategory, order string) {
	ids := strings.Split(order, ",")
	rank := make(map[string]int, len(ids))
	for i, id := range ids {
		rank[id] = len(ids) - i
	}
	slices.SortStableFunc(categories, func(a, b domain.AlbumCategory) int { return rank[b.ID] - rank[a.ID] })
}
