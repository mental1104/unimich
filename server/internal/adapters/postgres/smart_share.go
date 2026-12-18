package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"

	"strings"
	"time"
)

const sharePrefix = "fork-smart-share:"

func (s *MediaStore) SetSmartShareFilter(compile func([]byte) (domain.StructuredSearch, error)) {
	s.smartFilter = compile
}

func sharedAlbum(ctx context.Context, tx pgx.Tx, owner, id string) (string, error) {
	var album string
	err := tx.QueryRow(ctx, `SELECT a.id::text FROM user_metadata m JOIN album a ON a.id=(m.value->>'albumId')::uuid
 JOIN album_user au ON au."albumId"=a.id AND au."userId"=m."userId" AND au.role='owner'
 WHERE m."userId"=$1 AND m.key=$2 AND a."deletedAt" IS NULL FOR UPDATE OF a,au`, owner, sharePrefix+id).Scan(&album)

	return album, err
}

// 首次分享固定成员。重新打开管理页或旧客户端重试都不会扩大授权。
func (s *MediaStore) SharePreset(ctx context.Context, owner, id string) (string, error) {
	album, _, err := s.snapshot(ctx, owner, id, "", "")
	return album, err
}

func (s *MediaStore) ShareDelta(ctx context.Context, owner, id, album, revision string) (domain.ShareDelta, error) {
	if album == "" {
		return domain.ShareDelta{}, ports.ErrNotFound
	}
	_, delta, err := s.snapshot(ctx, owner, id, album, revision)
	return delta, err
}

func (s *MediaStore) snapshot(parent context.Context, owner, id, expected, revision string) (string, domain.ShareDelta, error) {
	var delta domain.ShareDelta
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", delta, err
	}
	defer tx.Rollback(ctx)
	var name string
	var conditions []byte
	err = tx.QueryRow(ctx, `SELECT name,conditions FROM fork_search_preset WHERE "userId"=$1 AND id=$2 FOR UPDATE`, owner, id).Scan(&name, &conditions)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", delta, ports.ErrNotFound
	}
	if err != nil {
		return "", delta, err
	}

	album, err := sharedAlbum(ctx, tx, owner, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", delta, err
	}
	if expected != "" && album != expected {
		return "", delta, ports.ErrNotFound
	}
	if expected == "" && album != "" {
		return album, delta, nil
	}
	if s.smartFilter == nil {
		return "", delta, errors.New("smart share compiler unavailable")
	}
	q, err := s.smartFilter(conditions)
	if err != nil {
		return "", delta, err
	}
	if album == "" {
		err = tx.QueryRow(ctx, `INSERT INTO album("albumName","customGroupName") SELECT p.name,f.name FROM fork_search_preset p LEFT JOIN fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId" WHERE p.id=$1 AND p."userId"=$2 RETURNING id::text`, id, owner).Scan(&album)
		if err != nil {
			return "", delta, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO album_user("albumId","userId",role) VALUES($1,$2,'owner')`, album, owner); err != nil {
			return "", delta, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO user_metadata("userId",key,value) VALUES($1,$2,jsonb_build_object('albumId',$3::text)) ON CONFLICT("userId",key) DO UPDATE SET value=excluded.value`, owner, sharePrefix+id, album); err != nil {
			return "", delta, err
		}
	}

	preview := expected != "" && revision == ""
	delta, err = appendSnapshot(ctx, tx, owner, album, q, preview, revision)
	if err != nil || preview {
		return album, delta, err
	}
	return album, delta, tx.Commit(ctx)
}

// 在同一条 SQL 内计算新增集合及摘要，防止预览后新入库的照片被一并授权。
func appendSnapshot(ctx context.Context, tx pgx.Tx, owner, album string, q domain.StructuredSearch, preview bool, revision string) (domain.ShareDelta, error) {
	var delta domain.ShareDelta
	b := searchSQL{args: []any{owner, album}}
	top, err := b.structuredBranch(q.Filter)
	if err != nil {
		return delta, err
	}
	var branches []string
	for _, branch := range q.Or {
		part, e := b.structuredBranch(branch)
		if e != nil {
			return delta, e
		}
		branches = append(branches, part)
	}
	if len(branches) > 0 {
		top += " AND (" + strings.Join(branches, " OR ") + ")"
	}

	var added int64
	confirm := b.bind(revision)
	write := b.bind(!preview)
	err = tx.QueryRow(ctx, `WITH wanted AS MATERIALIZED (
 SELECT asset.id FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id
 WHERE asset."ownerId"=$1 AND asset.visibility='timeline' AND asset."deletedAt" IS NULL AND `+top+`

AND NOT EXISTS (SELECT FROM album_asset aa WHERE aa."albumId"=$2 AND aa."assetId"=asset.id)
), summary AS (
SELECT count(*) AS n,encode(sha256(convert_to(($2::uuid)::text || ':' || coalesce(string_agg(id::text,',' ORDER BY id),''),'UTF8')),'hex') AS digest FROM wanted
), added AS (
INSERT INTO album_asset("albumId","assetId") SELECT $2,w.id FROM wanted w CROSS JOIN summary s WHERE `+write+`::boolean AND (`+confirm+`::text='' OR s.digest=`+confirm+`)
ON CONFLICT DO NOTHING RETURNING 1)
SELECT n,digest,(SELECT count(*) FROM added) FROM summary`, b.args...).Scan(&delta.Count, &delta.Revision, &added)
	if err != nil || preview {
		return delta, err
	}
	if (revision != "" && revision != delta.Revision) || added != delta.Count {
		return delta, &domain.Fault{Kind: domain.Conflict, Message: "Share changed; preview again"}
	}
	if added == 0 {
		return delta, nil
	}
	_, err = tx.Exec(ctx, `UPDATE album a SET "updatedAt"=now(),"albumThumbnailAssetId"=COALESCE(
(SELECT aa."assetId" FROM album_asset aa WHERE aa."albumId"=a.id AND aa."assetId"=a."albumThumbnailAssetId"),
 (SELECT s.id FROM album_asset aa JOIN asset s ON s.id=aa."assetId" WHERE aa."albumId"=a.id AND s."deletedAt" IS NULL AND s.visibility='timeline' ORDER BY s."fileCreatedAt" DESC,s.id LIMIT 1))

WHERE a.id=$1`, album)
	return delta, err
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
