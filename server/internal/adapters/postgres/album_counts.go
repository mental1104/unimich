package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
  (SELECT string_agg(concat_ws(':',t,pg_stat_get_tuples_inserted(t),
       pg_stat_get_tuples_updated(t),pg_stat_get_tuples_deleted(t)),',' ORDER BY t)
   FROM unnest(ARRAY['asset','asset_exif','asset_face','asset_file','tag_asset',
           'tag_closure','album_asset','ocr_search','person','person_group']::regclass[]) t))
WHERE current_setting('track_counts')='on'
  AND NOT EXISTS (SELECT 1 FROM partner WHERE "sharedWithId"=$1 AND "inTimeline")`

func (s *MediaStore) albumCountRevision(ctx context.Context, userID string) string {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	var version string
	if err := s.pool.QueryRow(ctx, albumCountRevisionSQL, userID).Scan(&version); err != nil {
		return ""
	}
	return version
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

func (s *MediaStore) albumSearchCount(ctx context.Context, userID string, b searchSQL, enabled bool) (int64, error) {
	if !enabled || s.AlbumCounts == nil {
		return s.searchCount(ctx, b)
	}
	version := s.albumCountRevision(ctx, userID)
	if version == "" {
		return s.searchCount(ctx, b)
	}
	key := albumCountKey(userID, version, b)
	if key == "" {
		return s.searchCount(ctx, b)
	}
	if n, ok := s.AlbumCounts.ReadAlbumCount(ctx, key); ok {
		return n, nil
	}
	total, err := s.searchCount(ctx, b)
	if err == nil && ctx.Err() == nil && s.albumCountRevision(ctx, userID) == version {
		s.AlbumCounts.WriteAlbumCount(ctx, key, total)
	}
	return total, err
}
