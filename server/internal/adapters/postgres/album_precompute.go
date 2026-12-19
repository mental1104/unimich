package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// 与相册页使用相同的人物排除和归档范围。权限或条件变化后不共用快照。
func (s *MediaStore) directoryFilter(raw []byte, album string, excluded []string) (domain.AlbumMediaFilter, error) {
	visible := domain.SearchCondition{Field: "visibility", Operator: "in", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: []string{"timeline", "archive"}}}
	var q domain.StructuredSearch
	if album != "" {
		q.Filter.Conditions = []domain.SearchCondition{{Field: "albumIds", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: []string{album}}}, visible}
	} else {
		var err error
		q, err = s.smartFilter(raw)
		if err != nil {
			return domain.AlbumMediaFilter{}, err
		}
		if len(excluded) > 0 {
			q.Filter.Conditions = append(q.Filter.Conditions, domain.SearchCondition{Field: "personIds", Operator: "none", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: excluded}})
		}
		var rule struct{ Directory struct{ Path string } }
		if err = json.Unmarshal(raw, &rule); err != nil {
			return domain.AlbumMediaFilter{}, err
		}
		for i, c := range q.Filter.Conditions {
			if c.Field == "visibility" && strings.HasPrefix(rule.Directory.Path, "/**/") {
				q.Filter.Conditions[i] = visible
			}
		}
		q.Filter.Conditions = append(q.Filter.Conditions, domain.SearchCondition{Field: "trashedAt", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchDate, Null: true}})
	}
	return domain.AlbumMediaFilter{Structured: &q}, nil
}

// 每轮重读当前目录，规则变更自然产生新键，已删除规则的快照到期回收。
// 单路执行并限制单项时长，避免前台翻页与后台首次计算抢占连接池。
func (s *MediaStore) RunAlbumPrecompute(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.precomputeAlbums(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Album media refresh deferred")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func (s *MediaStore) precomputeAlbums(ctx context.Context) error {
	// 最近变更过浏览偏好的分区优先，避免首次启动时常用相簿排在目录末尾。
	rows, err := s.pool.Query(ctx, `WITH directory AS (
 SELECT p."userId" AS owner,p.conditions::jsonb AS rule,'' AS album,
 max(pref."updatedAt") OVER (PARTITION BY p."userId",m."categoryId") AS recent
 FROM fork_search_preset p
 LEFT JOIN fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId"
 LEFT JOIN fork_album_group_category m ON m."userId"=p."userId" AND m."groupName"=f.name
 LEFT JOIN user_metadata pref ON pref."userId"=p."userId" AND pref.key='fork-browse:album:smart:'||p.id::text
 UNION ALL SELECT u."userId",NULL,a.id::text,NULL FROM album a JOIN album_user u ON u."albumId"=a.id WHERE a."deletedAt" IS NULL
 ), exclusions AS (
 SELECT u."userId",array_agg(e.key ORDER BY e.key) AS ids
 FROM user_metadata u CROSS JOIN LATERAL jsonb_each_text(CASE WHEN jsonb_typeof(u.value)='object' THEN u.value ELSE '{}'::jsonb END) e
 WHERE u.key='fork-browse:people-timeline' AND e.value='true' GROUP BY u."userId"
 )
 SELECT owner::text,rule,album,ids FROM directory LEFT JOIN exclusions ON "userId"=owner
 ORDER BY owner,recent DESC NULLS LAST,album`)
	if err != nil {
		return err
	}
	type item struct {
		user, album string
		excluded    []string
		raw         []byte
	}
	var items []item
	for rows.Next() {
		var x item
		if err = rows.Scan(&x.user, &x.raw, &x.album, &x.excluded); err != nil {
			rows.Close()
			return err
		}
		items = append(items, x)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	start := time.Now()
	var done, skipped, failed int
	for i := 0; i < len(items); {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		user := items[i].user
		batch := make([]domain.AlbumMediaFilter, 0, 12)
		for i < len(items) && items[i].user == user && len(batch) < cap(batch) {
			x := items[i]
			i++
			f, e := s.directoryFilter(x.raw, x.album, x.excluded)
			if e != nil {
				skipped++
				continue
			}
			batch = append(batch, f)
		}
		if len(batch) == 0 {
			continue
		}
		if !s.AlbumCounts.AlbumCacheAvailable(ctx) {
			return errors.New("album cache unavailable")
		}
		results, e := s.albumMediaBatch(ctx, user, false, batch, true)
		if e != nil {
			return e
		}
		for _, r := range results {
			if r != nil {
				done++
			} else {
				failed++
			}
		}
	}
	slog.Info("Album media refresh complete", "checked", done, "unsupported", skipped, "deferred", failed, "elapsed_ms", time.Since(start).Milliseconds())
	return nil
}
