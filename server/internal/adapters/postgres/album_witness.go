package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

// 每类只保留一个命中成员的摘要。删除或移出最后一个已知命中时才重新找该类。
type albumWitness struct {
	Cursor, Dependencies string
	Image, Video         string
}

func witnessHash(key, id string) string {
	if id == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key+id)))
}

func (s *MediaStore) albumWitnesses(ctx context.Context, user string, b searchSQL) (*domain.AlbumMedia, error) {
	hash := albumCountKey(user, "presence-v1", b)
	if hash == "" {
		return nil, fmt.Errorf("invalid media key")
	}
	key := "presence:" + hash
	raw := s.AlbumCounts.ReadAlbumSnapshot(ctx, key)
	var old, next albumWitness
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	pred := strings.Join(b.conditions, " AND ")
	if err = tx.QueryRow(ctx, albumCheckpoint, user, albumRelations(pred)).Scan(&next.Cursor, &next.Dependencies); err != nil {
		return nil, err
	}
	full := json.Unmarshal([]byte(raw), &old) != nil || old.Cursor == "" || old.Dependencies != next.Dependencies
	if !full {
		next.Image, next.Video = old.Image, old.Video
		full, err = next.update(ctx, tx, b, key, pred, old.Cursor)
		if err != nil {
			return nil, err
		}
	}
	needImage := full || old.Image != "" && next.Image == ""
	needVideo := full || old.Video != "" && next.Video == ""
	if needImage || needVideo {
		find := func(kind string, needed bool) string {
			if !needed {
				return "''"
			}
			return `COALESCE((SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE (` + pred + `) AND asset.type='` + kind + `' LIMIT 1),'')`
		}
		var image, video string
		if err = tx.QueryRow(ctx, "SELECT "+find("IMAGE", needImage)+","+find("VIDEO", needVideo), b.args...).Scan(&image, &video); err != nil {
			return nil, err
		}
		if needImage {
			next.Image = witnessHash(key, image)
		}
		if needVideo {
			next.Video = witnessHash(key, video)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	if next != old {
		data, _ := json.Marshal(next)
		s.AlbumCounts.CompareAlbumSnapshot(ctx, key, raw, string(data))
	}
	return &domain.AlbumMedia{Image: next.Image != "", Video: next.Video != ""}, nil
}

// 使用与总数一致的重叠游标；重放同一变更不会累加计数。超出窗口则安全重建。
func (a *albumWitness) update(ctx context.Context, tx pgx.Tx, b searchSQL, key, pred, cursor string) (bool, error) {
	p := b.bind(cursor) + "::uuid"
	rows, err := tx.Query(ctx, `WITH changed AS MATERIALIZED (
 SELECT id FROM (
 (SELECT id FROM asset WHERE "updateId">=`+p+` LIMIT 1025)
 UNION ALL (SELECT "assetId" FROM asset_exif WHERE "updateId">=`+p+` LIMIT 1025)
 UNION ALL (SELECT "assetId" FROM asset_audit WHERE id>=`+p+` LIMIT 1025)
 ) d LIMIT 1025)
 SELECT c.id::text,CASE WHEN asset.id IS NOT NULL AND (`+pred+`) THEN asset.type::text ELSE '' END
 FROM changed c LEFT JOIN asset ON asset.id=c.id LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`, b.args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for n := 0; rows.Next(); n++ {
		if n >= 1024 {
			return true, nil
		}
		var id, kind string
		if err = rows.Scan(&id, &kind); err != nil {
			return false, err
		}
		h := witnessHash(key, id)
		if h == a.Image {
			a.Image = ""
		}
		if h == a.Video {
			a.Video = ""
		}
		if kind == "IMAGE" && a.Image == "" {
			a.Image = h
		}
		if kind == "VIDEO" && a.Video == "" {
			a.Video = h
		}
	}
	return false, rows.Err()
}
