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
	"strconv"
)

// 兼容历史关闭“视为已整理”的例外。与匹配条件分开，兼容旧客户端读写和共享编译。
const keepPendingPrefix = "fork-keep-pending:"

// searchPresetModel 将 row 转为边界条件 JSON 与归属，不暴露内部 userId/sortOrder。
func searchPresetModel(row sqlcgen.ForkSearchPreset) domain.SearchPreset {
	return domain.SearchPreset{ID: row.ID, Name: row.Name, Conditions: row.Conditions, FolderID: row.FolderId}
}

// searchPresetError 仅将已知唯一冲突与无行状态转为端口错误，其他 err 保留。
func searchPresetError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ports.ErrSearchPresetConflict
	}
	return databaseError(err)
}

// SearchPresets 在 ctx 下查询 userID，byPosition 区分目录排序与旧名称列表。
func (s *MediaStore) SearchPresets(ctx context.Context, userID string, byPosition bool) ([]domain.SearchPreset, error) {
	rows, e := s.q.SearchPresets(ctx, sqlcgen.SearchPresetsParams{UserID: userID, ByPosition: byPosition})
	result := make([]domain.SearchPreset, 0, len(rows))
	for _, row := range rows {
		result = append(result, searchPresetModel(row))
	}
	if e != nil {
		return nil, e
	}
	covers, e := s.q.SearchPresetCovers(ctx, userID)
	if e != nil {
		return nil, e
	}
	byID := map[string]string{}
	for _, cover := range covers {
		byID[cover.ID] = cover.AssetID
	}
	kept, e := s.pool.Query(ctx, disabledPresets, userID)
	if e != nil {
		return nil, e
	}
	defer kept.Close()
	keys := map[string]bool{}
	for kept.Next() {
		var key string
		if e = kept.Scan(&key); e != nil {
			return nil, e
		}
		keys[key] = true
	}
	if e = kept.Err(); e != nil {
		return nil, e
	}
	for i := range result {
		if keys[result[i].ID] {
			result[i].CountsAsOrganized = new(false)
		}
		if id, ok := byID[result[i].ID]; ok {
			result[i].CoverAssetID = &id
		}
	}
	if byPosition {
		dates, err := s.pool.Query(ctx, `SELECT key, coalesce(value->>'createdAt',''),coalesce(value->>'updatedAt','') FROM user_metadata WHERE "userId"=$1 AND key LIKE $2`, userID, presetDatePrefix+"%")
		if err != nil {
			return nil, err
		}
		defer dates.Close()
		byKey := make(map[string]*domain.SearchPreset, len(result))
		for i := range result {
			byKey[presetDatePrefix+result[i].ID] = &result[i]
		}
		for dates.Next() {
			var key, created, updated string
			if err := dates.Scan(&key, &created, &updated); err != nil {
				return nil, err
			}
			if p := byKey[key]; p != nil {
				p.CreatedAt, p.UpdatedAt = created, updated
			}
		}
		if err := dates.Err(); err != nil {
			return nil, err
		}
		return result, s.shareCatalog(ctx, userID, result)
	}
	return result, nil
}

// SearchPresetFolders 在 ctx 下按个人顺序读取 userID 的一级目录，未排序时按名称。
func (s *MediaStore) SearchPresetFolders(ctx context.Context, userID string) ([]domain.SearchPresetFolder, error) {
	rows, e := s.q.SearchPresetFolders(ctx, userID)
	result := make([]domain.SearchPresetFolder, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.SearchPresetFolder{ID: r.ID, Name: r.Name})
	}
	return result, e
}

// SearchPresetFolderExists 在 ctx 下检查 userID/id，不加载外部目录资料。
func (s *MediaStore) SearchPresetFolderExists(ctx context.Context, userID, id string) (bool, error) {
	return s.q.SearchPresetFolderExists(ctx, sqlcgen.SearchPresetFolderExistsParams{UserId: userID, ID: id})
}

// 旧客户端 PATCH 不带开关时沿用原值，显式开启后移除例外。
func savePresetOrganization(ctx context.Context, tx pgx.Tx, userID string, preset *domain.SearchPreset, organized *bool) error {
	if organized != nil {
		// 旧版编辑器显式切换时也写入单簿优先级，保留旧版关闭标记的兼容性。
		_, err := tx.Exec(ctx, `INSERT INTO user_metadata AS m ("userId",key,value)
 VALUES ($1,'fork-browse:album-organization',jsonb_build_object($2::text,$3::text))
 ON CONFLICT ("userId",key) DO UPDATE SET value=m.value||EXCLUDED.value`, userID, "smart:"+preset.ID, strconv.FormatBool(*organized))
		if err != nil {
			return err
		}
		q := sqlcgen.New(tx)
		key := keepPendingPrefix + preset.ID
		if *organized {
			err = q.DeleteUserMetadata(ctx, sqlcgen.DeleteUserMetadataParams{UserId: userID, Key: key})
		} else {
			err = q.PutUserMetadata(ctx, sqlcgen.PutUserMetadataParams{UserId: userID, Key: key, Value: []byte("true")})
		}
		if err != nil {
			return err
		}
	}
	var disabled bool
	if err := tx.QueryRow(ctx, `SELECT $2::text IN (`+disabledPresets+`)`, userID, preset.ID).Scan(&disabled); err != nil {
		return err
	}
	if disabled {
		preset.CountsAsOrganized = new(false)
	}
	return nil
}

const presetDatePrefix = "fork-search-dates:"

// 历史规则没有创建时间，编辑时只补充修改时间。
func recordPresetDate(ctx context.Context, tx pgx.Tx, userID, id string, create bool) error {
	_, err := tx.Exec(ctx, `INSERT INTO user_metadata AS m ("userId",key,value)
VALUES ($1,$2,jsonb_build_object('updatedAt',now()) || CASE WHEN $3 THEN jsonb_build_object('createdAt',now()) ELSE '{}'::jsonb END)
ON CONFLICT ("userId",key) DO UPDATE SET value=m.value || EXCLUDED.value`, userID, presetDatePrefix+id, create)
	return err
}

// CreateSearchPreset 在 ctx 下保存 userID/input，原 DO NOTHING 的无行结果表示重名。
func (s *MediaStore) CreateSearchPreset(ctx context.Context, userID string, input domain.SearchPresetInput) (domain.SearchPreset, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.SearchPreset{}, e
	}
	defer tx.Rollback(ctx)
	r, e := s.q.WithTx(tx).CreateSearchPreset(ctx, sqlcgen.CreateSearchPresetParams{UserId: userID, Name: input.Name, Conditions: input.Conditions, FolderId: input.FolderID})
	if errors.Is(e, pgx.ErrNoRows) {
		e = ports.ErrSearchPresetConflict
	}
	if e != nil {
		return domain.SearchPreset{}, e
	}
	preset := searchPresetModel(r)
	if e = savePresetOrganization(ctx, tx, userID, &preset, input.CountsAsOrganized); e != nil {
		return domain.SearchPreset{}, e
	}
	if e = recordPresetDate(ctx, tx, userID, r.ID, true); e != nil {
		return domain.SearchPreset{}, e
	}
	return preset, tx.Commit(ctx)
}

// UpdateSearchPreset 在 ctx 下更新 userID/id；input 未提供 folderId 时保持旧归属。
func (s *MediaStore) UpdateSearchPreset(ctx context.Context, userID, id string, input domain.SearchPresetInput) (domain.SearchPreset, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return domain.SearchPreset{}, e
	}
	defer tx.Rollback(ctx)
	r, e := s.q.WithTx(tx).UpdateSearchPreset(ctx, sqlcgen.UpdateSearchPresetParams{UserID: userID, ID: id, Name: input.Name, Conditions: input.Conditions, SetFolder: input.SetFolder, FolderID: input.FolderID})
	if e != nil {
		return domain.SearchPreset{}, searchPresetError(e)
	}
	if !input.SessionEdit {
		if _, err := sharedAlbum(ctx, tx, userID, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return domain.SearchPreset{}, err
		} else if err == nil {
			return domain.SearchPreset{}, &domain.Fault{Kind: domain.Forbidden, Message: "Login session required for shared rules"}
		}
	}
	preset := searchPresetModel(r)
	if e = savePresetOrganization(ctx, tx, userID, &preset, input.CountsAsOrganized); e != nil {
		return domain.SearchPreset{}, e
	}
	if e = recordPresetDate(ctx, tx, userID, id, false); e != nil {
		return domain.SearchPreset{}, e
	}
	return preset, tx.Commit(ctx)
}

// DeleteSearchPreset 在 ctx 下删除 userID/id，返回实际影响一行与否。
func (s *MediaStore) DeleteSearchPreset(ctx context.Context, userID, id string) (bool, error) {

	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, e = q.LockSearchPresetOwner(ctx, userID); e != nil {
		return false, e
	}
	n, e := q.DeleteSearchPreset(ctx, sqlcgen.DeleteSearchPresetParams{UserId: userID, ID: id})
	if e != nil {
		return false, e
	}
	if n == 1 {
		var active bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM user_metadata m JOIN album a ON a.id=(m.value->>'albumId')::uuid WHERE m."userId"=$1 AND m.key=$2 AND a."deletedAt" IS NULL AND (EXISTS(SELECT FROM album_user au WHERE au."albumId"=a.id AND au.role!='owner') OR EXISTS(SELECT FROM shared_link l WHERE l."albumId"=a.id)))`, userID, sharePrefix+id).Scan(&active)
		if e != nil {
			return false, e
		}
		if active {
			return false, &domain.Fault{Kind: domain.Conflict, Message: "Remove album shares before deleting the rule"}
		}
		if _, e = tx.Exec(ctx, `DELETE FROM user_metadata WHERE "userId"=$1 AND key IN ($2,$3)`, userID, sharePrefix+id, presetDatePrefix+id); e != nil {
			return false, e
		}
		if e = q.ClearSearchPresetCover(ctx, sqlcgen.ClearSearchPresetCoverParams{UserId: userID, Column2: id}); e != nil {
			return false, e
		}
		if e = q.DeleteUserMetadata(ctx, sqlcgen.DeleteUserMetadataParams{UserId: userID, Key: keepPendingPrefix + id}); e != nil {
			return false, e
		}
	}
	return n == 1, tx.Commit(ctx)
}

// SaveSearchPresetFolder 在 ctx 下为 userID 保存 name；id 空时新建，其他情况只改自有目录。
func (s *MediaStore) SaveSearchPresetFolder(ctx context.Context, userID, id, name string) (domain.SearchPresetFolder, error) {
	if id == "" {
		r, e := s.q.CreateSearchPresetFolder(ctx, sqlcgen.CreateSearchPresetFolderParams{UserId: userID, Name: name})
		return domain.SearchPresetFolder{ID: r.ID, Name: r.Name}, searchPresetError(e)
	}
	r, e := s.q.UpdateSearchPresetFolder(ctx, sqlcgen.UpdateSearchPresetFolderParams{UserId: userID, ID: id, Name: name})
	return domain.SearchPresetFolder{ID: r.ID, Name: r.Name}, searchPresetError(e)
}

// DeleteSearchPresetFolder 在 ctx 下删除 userID/id，由真实 FK 将成员归回未分组。
func (s *MediaStore) DeleteSearchPresetFolder(ctx context.Context, userID, id string) (bool, error) {

	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, e = q.LockSearchPresetOwner(ctx, userID); e != nil {
		return false, e
	}
	n, e := q.DeleteSearchPresetFolder(ctx, sqlcgen.DeleteSearchPresetFolderParams{UserId: userID, ID: id})
	if e != nil {
		return false, e
	}
	if n == 1 {
		if e = q.DeleteUserMetadata(ctx, sqlcgen.DeleteUserMetadataParams{UserId: userID, Key: "fork-album-group-label:" + id}); e != nil {
			return false, e
		}
		rows, e := q.SearchPresetFolders(ctx, userID)
		if e != nil {
			return false, e
		}
		ids := []string{}
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		if e = saveFolderOrder(ctx, q, userID, ids); e != nil {
			return false, e
		}
	}
	return n == 1, tx.Commit(ctx)
}

// samePresetFolder 对 a/b 做原 JS 严格可空字符串比较，不折叠 UUID 大小写。
func samePresetFolder(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// MoveSearchPreset 在 ctx 下锁 userID 后验证 id/position，成功时仅更新目标组位置和归属；失败全部回滚。
func (s *MediaStore) MoveSearchPreset(ctx context.Context, userID, id string, p domain.SearchPresetPosition) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, e = q.LockSearchPresetOwner(ctx, userID); e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			return false, nil
		}
		return false, e
	}
	rules, e := q.SearchPresets(ctx, sqlcgen.SearchPresetsParams{UserID: userID, ByPosition: true})
	if e != nil {
		return false, e
	}
	found := false
	for _, r := range rules {
		found = found || r.ID == id
	}
	if !found {
		return false, nil
	}
	if p.FolderID != nil {
		ok, e := q.SearchPresetFolderExists(ctx, sqlcgen.SearchPresetFolderExistsParams{UserId: userID, ID: *p.FolderID})
		if e != nil || !ok {
			return false, e
		}
	}
	target := []sqlcgen.ForkSearchPreset{}
	for _, r := range rules {
		if r.ID != id && samePresetFolder(r.FolderId, p.FolderID) {
			target = append(target, r)
		}
	}
	index := len(target)
	if p.BeforeID != nil {
		index = -1
		for i, r := range target {
			if r.ID == *p.BeforeID {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return false, nil
	}
	target = append(target, sqlcgen.ForkSearchPreset{})
	copy(target[index+1:], target[index:])
	target[index] = sqlcgen.ForkSearchPreset{ID: id, FolderId: p.FolderID}
	for i, r := range target {
		if e = q.SetSearchPresetPosition(ctx, sqlcgen.SetSearchPresetPositionParams{UserId: userID, ID: r.ID, FolderId: p.FolderID, SortOrder: int32(i)}); e != nil {
			return false, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return false, e
	}
	return true, nil
}

// SetSearchPresetCover 使用同一 owner 锁避免删除规则与写入封面交叉；无目标时不泄漏其他账号资料。
func (s *MediaStore) SetSearchPresetCover(ctx context.Context, userID, id string, assetID *string) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, e = q.LockSearchPresetOwner(ctx, userID); e != nil {
		return false, e
	}
	rows, e := q.SearchPresets(ctx, sqlcgen.SearchPresetsParams{UserID: userID, ByPosition: true})
	if e != nil {
		return false, e
	}
	found := false
	for _, row := range rows {
		if row.ID == id {
			found = true
			break
		}
	}
	if !found {
		return false, nil
	}
	if assetID == nil {
		e = q.ClearSearchPresetCover(ctx, sqlcgen.ClearSearchPresetCoverParams{UserId: userID, Column2: id})
	} else {
		var n int64
		n, e = q.SetSearchPresetCover(ctx, sqlcgen.SetSearchPresetCoverParams{UserID: userID, ID: id, AssetID: *assetID})
		if e == nil && n == 0 {
			return false, nil
		}
	}
	if e != nil {
		return false, e
	}
	return true, tx.Commit(ctx)
}

// saveFolderOrder 使用已有个人展示元数据，不执行 DDL 或写入任何规则条件。
func saveFolderOrder(ctx context.Context, q *sqlcgen.Queries, userID string, ids []string) error {
	value, e := json.Marshal(struct {
		IDs []string `json:"ids"`
	}{ids})
	if e != nil {
		return e
	}
	return q.PutUserMetadata(ctx, sqlcgen.PutUserMetadataParams{UserId: userID, Key: "fork-search-folder-order", Value: value})
}

// MoveSearchPresetFolder 与规则移动共用 owner 锁，删除或并发移动不会留下半次排序。
func (s *MediaStore) MoveSearchPresetFolder(ctx context.Context, userID, id string, beforeID *string) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, e = q.LockSearchPresetOwner(ctx, userID); e != nil {
		return false, e
	}
	rows, e := q.SearchPresetFolders(ctx, userID)
	if e != nil {
		return false, e
	}
	ids := []string{}
	found := false
	for _, row := range rows {
		if row.ID == id {
			found = true
			continue
		}
		ids = append(ids, row.ID)
	}
	if !found {
		return false, nil
	}
	if beforeID != nil && *beforeID == id {
		return true, nil
	}
	index := len(ids)
	if beforeID != nil {
		index = -1
		for i, v := range ids {
			if v == *beforeID {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return false, nil
	}
	ids = append(ids, "")
	copy(ids[index+1:], ids[index:])
	ids[index] = id
	if e = saveFolderOrder(ctx, q, userID, ids); e != nil {
		return false, e
	}
	return true, tx.Commit(ctx)
}
