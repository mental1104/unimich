package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// 使用同步索引捕捉新资产、移入回收站和 EXIF 修改。关系表及硬删除结合
// PostgreSQL 的写入统计失效，统计发布可能略有延迟，Redis 过期时间兜底。
// 有伙伴共享的账号不复用旧可见范围。重启及统计重置后使用新的版本。
const albumCountRevisionSQL = `
SELECT concat_ws('|', current_database(), pg_postmaster_start_time(),
  (SELECT stats_reset FROM pg_stat_database WHERE datname=current_database()),
  (SELECT "updateId" FROM asset ORDER BY "updateId" DESC LIMIT 1),
  (SELECT "updateId" FROM asset_exif ORDER BY "updateId" DESC LIMIT 1),
  (SELECT id FROM asset_audit ORDER BY id DESC LIMIT 1),
  (SELECT string_agg(concat_ws(':',t,pg_stat_get_tuples_inserted(t),
       pg_stat_get_tuples_updated(t),pg_stat_get_tuples_deleted(t)),',' ORDER BY t)
   FROM unnest(ARRAY['asset','asset_exif','asset_face','asset_file','tag_asset',
           'tag_closure','album_asset','album_user','ocr_search','person','person_group']::regclass[]) t))
WHERE current_setting('track_counts')='on'
  AND NOT EXISTS (SELECT 1 FROM partner WHERE "sharedWithId"=$1 AND "inTimeline")`

func (s *MediaStore) albumCountRevision(ctx context.Context, userID string) (string, error) {
	// 封面和统计可能占满连接池。排队遵循调用方截止时间，取到连接后才计 SQL 预算。
	start := time.Now()
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Release()
	queued := time.Since(start)
	queryCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	var version string
	err = conn.QueryRow(queryCtx, albumCountRevisionSQL, userID).Scan(&version)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if ctx.Err() == nil && (err != nil || queued >= 200*time.Millisecond) {
		slog.WarnContext(ctx, "Album media revision delayed", "queue_ms", queued.Milliseconds(), "query_ms", (time.Since(start) - queued).Milliseconds(), "failed", err != nil)
	}
	return version, err
}

// 在权限校验、可见范围和查询条件编译完成后生成键。规则、用户或依赖数据
// 不同即不命中；不将原始路径、人物及其他筛选参数写入 Redis。
func albumCountKey(userID, version string, b searchSQL) string {
	raw, err := json.Marshal([]any{userID, version, b.conditions, b.args})
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// 每本相簿独立保留上次统计时的成员摘要。游标不随无关写入前移，
// 旧游标到现在的变更可重复核验，无须刷新 Redis 或延长 TTL。
type albumSnapshot struct {
	Cursor, Dependencies string
	Total                int64
	Members              []byte
	Digest               [32]byte
}

const albumMemberLimit = 8192

// 与人物图谱增量同步一样，给未提交事务和同毫秒 UUID 留出重叠。
// 只为实际引用且不能从资产变更完整还原的关系读取写入统计。
const albumCheckpoint = `
SELECT immich_uuid_v7(least(transaction_timestamp(),(SELECT min(xact_start)
 FROM pg_stat_activity WHERE datname=current_database() AND backend_type='client backend'))
 - interval '1 second')::text,
 concat_ws('|',current_database(),pg_postmaster_start_time(),
 (SELECT stats_reset FROM pg_stat_database WHERE datname=current_database()),
 pg_stat_get_tuples_deleted('asset_exif'::regclass),
 (SELECT string_agg(concat_ws(':',t,pg_stat_get_tuples_inserted(t),
 pg_stat_get_tuples_updated(t),pg_stat_get_tuples_deleted(t)),',' ORDER BY t)
 FROM unnest($2::text[]) names(n) CROSS JOIN LATERAL (SELECT n::regclass AS t) rel))
WHERE current_setting('track_counts')='on' AND NOT EXISTS
 (SELECT 1 FROM partner WHERE "sharedWithId"=$1 AND "inTimeline")`

func albumRelations(predicate string) []string {
	var tables []string
	for _, t := range []string{"tag_asset", "tag_closure", "asset_file", "album_asset", "asset_face", "ocr_search", "person_group", "album_user", "fork_photo_edit_version"} {
		if strings.Contains(predicate, t) {
			tables = append(tables, t)
		}
	}
	// 版本扩展等跨资产谓词还需重新核验同组的其他成员。
	if strings.Contains(predicate, "FROM asset ") || strings.Contains(predicate, "JOIN asset ") {
		tables = append(tables, "asset", "asset_exif")
	}
	return tables
}

func (s *MediaStore) albumSearchCount(ctx context.Context, userID string, b searchSQL, enabled bool) (int64, error) {
	if enabled && s.AlbumCounts != nil {
		if key := albumCountKey(userID, "members-v1", b); key != "" {
			if n, ok := s.cachedAlbumCount(ctx, userID, key, b); ok {
				return n, nil
			}
		}
	}
	return s.searchCount(ctx, b)
}

func (s *MediaStore) cachedAlbumCount(ctx context.Context, userID, key string, b searchSQL) (int64, bool) {
	raw := s.AlbumCounts.ReadAlbumSnapshot(ctx, key)
	var old, next albumSnapshot
	hit := json.Unmarshal([]byte(raw), &old) == nil && old.Cursor != "" && old.Total >= 0 && (old.Total > albumMemberLimit || int64(len(old.Members)) == 16*old.Total)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return 0, false
	}
	defer tx.Rollback(ctx)
	predicate := strings.Join(b.conditions, " AND ")
	if err = tx.QueryRow(ctx, albumCheckpoint, userID, albumRelations(predicate)).Scan(&next.Cursor, &next.Dependencies); err != nil {
		return 0, false
	}
	if hit && old.Dependencies == next.Dependencies {
		next.Total, next.Members = old.Total, slices.Clone(old.Members)
		next.Digest = old.Digest
		ok, err := next.applyAlbumChanges(ctx, tx, b, key, predicate, old.Cursor)
		if err != nil {
			return 0, false
		}
		if ok && next.Total == old.Total && (next.Total > albumMemberLimit || slices.Equal(next.Members, old.Members)) {
			return old.Total, true
		}
		if !ok {
			hit = false
		}
	} else {
		hit = false
	}
	if !hit {
		next.Total, next.Members, next.Digest = 0, nil, [32]byte{}
		rows, err := tx.Query(ctx, `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+predicate, b.args...)
		if err != nil {
			return 0, false
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) != nil {
				return 0, false
			}
			next.addMember(key, id)
		}
		if rows.Err() != nil {
			return 0, false
		}
		if next.Total == old.Total && next.Digest == old.Digest && raw != "" && old.Cursor != "" {
			return next.Total, true
		}
	}
	if tx.Commit(ctx) != nil {
		return 0, false
	}
	data, err := json.Marshal(next)
	if err == nil {
		s.AlbumCounts.CompareAlbumSnapshot(ctx, key, raw, string(data))
	}
	return next.Total, true
}

// 摘要与相簿绑定，顺序无关。大相簿只保留整体摘要，变更时退回完整核验。
func (a *albumSnapshot) addMember(key, id string) {
	h := sha256.Sum256([]byte(key + id))
	for i := range h {
		a.Digest[i] ^= h[i]
	}
	a.Total++
	if a.Total <= albumMemberLimit {
		a.Members = append(a.Members, h[:16]...)
	} else {
		a.Members = nil
	}
}

func (a *albumSnapshot) applyAlbumChanges(ctx context.Context, tx pgx.Tx, b searchSQL, key, predicate, cursor string) (bool, error) {
	p := b.bind(cursor) + "::uuid"
	sql := `WITH changed AS MATERIALIZED (
 SELECT id FROM asset WHERE "updateId">=` + p + `
 UNION SELECT "assetId" FROM asset_exif WHERE "updateId">=` + p + `
 UNION SELECT "assetId" FROM asset_audit WHERE id>=` + p + `
 LIMIT 1025)
 SELECT c.id::text,COALESCE(asset.id IS NOT NULL AND (` + predicate + `),false)
 FROM changed c LEFT JOIN asset ON asset.id=c.id LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`
	rows, err := tx.Query(ctx, sql, b.args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for n := 0; rows.Next(); n++ {
		if n >= 1024 || a.Total > albumMemberLimit {
			return false, nil
		}
		var id string
		var matches bool
		if err := rows.Scan(&id, &matches); err != nil {
			return false, err
		}
		h := sha256.Sum256([]byte(key + id))
		i := 0
		for i < len(a.Members) && !slices.Equal(a.Members[i:i+16], h[:16]) {
			i += 16
		}
		if matches && i == len(a.Members) {
			a.addMember(key, id)
		}
		if !matches && i < len(a.Members) {
			a.Members = slices.Delete(a.Members, i, i+16)
			a.Total--
			for j := range h {
				a.Digest[j] ^= h[j]
			}
		}
	}
	return true, rows.Err()
}
