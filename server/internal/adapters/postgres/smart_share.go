package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"strings"
	"time"
)

const sharePrefix = "fork-smart-share:"

// StartSmartShares 仅 API 启动一次。逐本限时刷新，事务失败时保留上次完整结果。
func (s *MediaStore) StartSmartShares(ctx context.Context, compile func([]byte) (domain.StructuredSearch, error)) {
	s.smartFilter = compile
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if err := s.refreshShares(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("Smart album refresh incomplete", "error", err)
			}
		}
	}()
}

func (s *MediaStore) refreshShares(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT p."userId"::text,p.id::text FROM user_metadata m JOIN fork_search_preset p ON p."userId"=m."userId" AND m.key='fork-smart-share:'||p.id::text JOIN "user" u ON u.id=p."userId" AND u."deletedAt" IS NULL WHERE m.key LIKE 'fork-smart-share:%' ORDER BY p.id`)
	if err != nil {
		return err
	}
	type ref struct{ Owner, ID string }
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ref])
	if err != nil {
		return err
	}
	var failed error
	for _, r := range refs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err = s.syncShare(ctx, r.Owner, r.ID, false); err != nil {
			failed = err
		}
	}
	return failed
}

// SharePreset 仅显式请求可新建承载相簿，后台任务不得复活已删除的共享。
func (s *MediaStore) SharePreset(ctx context.Context, owner, id string) (string, error) {
	return s.syncShare(ctx, owner, id, true)
}

func (s *MediaStore) syncShare(parent context.Context, owner, id string, create bool) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var name string
	var conditions []byte
	err = tx.QueryRow(ctx, `SELECT name,conditions FROM fork_search_preset WHERE "userId"=$1 AND id=$2 FOR UPDATE`, owner, id).Scan(&name, &conditions)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ports.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	album, err := s.applyShare(ctx, tx, owner, id, name, conditions, create, true)
	if err != nil {
		return "", err
	}
	return album, tx.Commit(ctx)
}

func (s *MediaStore) applyShare(ctx context.Context, tx pgx.Tx, owner, id, name string, conditions []byte, create, session bool) (string, error) {
	var album string
	err := tx.QueryRow(ctx, `SELECT a.id::text FROM user_metadata m JOIN album a ON a.id=(m.value->>'albumId')::uuid
 JOIN album_user au ON au."albumId"=a.id AND au."userId"=m."userId" AND au.role='owner'
 WHERE m."userId"=$1 AND m.key=$2 AND a."deletedAt" IS NULL FOR UPDATE OF a,au`, owner, sharePrefix+id).Scan(&album)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if album == "" && !create {
		return "", nil
	}
	if !session {
		return "", &domain.Fault{Kind: domain.Forbidden, Message: "Login session required for shared rules"}
	}
	if s.smartFilter == nil {
		return "", errors.New("smart share compiler unavailable")
	}
	q, err := s.smartFilter(conditions)
	if err != nil {
		return "", err
	}
	if album == "" {
		err = tx.QueryRow(ctx, `INSERT INTO album("albumName","customGroupName") SELECT p.name,f.name FROM fork_search_preset p LEFT JOIN fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId" WHERE p.id=$1 AND p."userId"=$2 RETURNING id::text`, id, owner).Scan(&album)
		if err != nil {
			return "", err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO album_user("albumId","userId",role) VALUES($1,$2,'owner')`, album, owner); err != nil {
			return "", err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO user_metadata("userId",key,value) VALUES($1,$2,jsonb_build_object('albumId',$3::text)) ON CONFLICT("userId",key) DO UPDATE SET value=excluded.value`, owner, sharePrefix+id, album); err != nil {
			return "", err
		}
	}
	if err = syncShareMembers(ctx, tx, owner, album, name, q); err != nil {
		return "", err
	}
	return album, nil
}

// 只计算本人时间线，不转授伙伴、其他相簿及锁定内容。编辑者自己添加的媒体保留。
// 同一语句读取规则匹配与现有成员，按差集写入，未变化的关系保留原同步标识。
func syncShareMembers(ctx context.Context, tx pgx.Tx, owner, album, name string, q domain.StructuredSearch) error {
	b := searchSQL{args: []any{owner, album}}
	top, err := b.structuredBranch(q.Filter)
	if err != nil {
		return err
	}
	var branches []string
	for _, branch := range q.Or {
		part, e := b.structuredBranch(branch)
		if e != nil {
			return e
		}
		branches = append(branches, part)
	}
	if len(branches) > 0 {
		top += " AND (" + strings.Join(branches, " OR ") + ")"
	}
	var changed bool
	err = tx.QueryRow(ctx, `WITH wanted AS MATERIALIZED (
 SELECT asset.id FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id
 WHERE asset."ownerId"=$1 AND asset.visibility='timeline' AND asset."deletedAt" IS NULL AND `+top+`
 ), removed AS (
 DELETE FROM album_asset aa USING asset s WHERE aa."albumId"=$2 AND aa."assetId"=s.id AND s."ownerId"=$1
 AND NOT EXISTS(SELECT FROM wanted w WHERE w.id=s.id) RETURNING aa."assetId"
 ), added AS (
 INSERT INTO album_asset("albumId","assetId") SELECT $2,w.id FROM wanted w
 WHERE NOT EXISTS(SELECT FROM album_asset aa WHERE aa."albumId"=$2 AND aa."assetId"=w.id)
 ON CONFLICT DO NOTHING RETURNING "assetId"
 ) SELECT EXISTS(SELECT FROM removed) OR EXISTS(SELECT FROM added)`, b.args...).Scan(&changed)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE album a SET "albumName"=$2,"updatedAt"=now(),"albumThumbnailAssetId"=COALESCE(
 (SELECT aa."assetId" FROM album_asset aa WHERE aa."albumId"=a.id AND aa."assetId"=a."albumThumbnailAssetId"),
 (SELECT s.id FROM album_asset aa JOIN asset s ON s.id=aa."assetId" WHERE aa."albumId"=a.id AND s."deletedAt" IS NULL AND s.visibility='timeline' ORDER BY s."fileCreatedAt" DESC,s.id LIMIT 1))
 WHERE a.id=$1 AND ($3::boolean OR a."albumName" IS DISTINCT FROM $2)`, album, name, changed)
	return err
}

func (s *MediaStore) shareCatalog(ctx context.Context, owner string, items []domain.SearchPreset) error {
	rows, err := s.pool.Query(ctx, `SELECT m.key,a.id::text FROM user_metadata m JOIN album a ON a.id=(m.value->>'albumId')::uuid JOIN album_user au ON au."albumId"=a.id AND au."userId"=m."userId" AND au.role='owner' WHERE m."userId"=$1 AND m.key LIKE 'fork-smart-share:%' AND a."deletedAt" IS NULL`, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	links := map[string]string{}
	for rows.Next() {
		var key, album string
		if err = rows.Scan(&key, &album); err != nil {
			return err
		}
		links[key] = album
	}
	for i := range items {
		items[i].SharedAlbumID = links[sharePrefix+items[i].ID]
	}
	return rows.Err()
}
