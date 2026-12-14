package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mental1104/immich/server/internal/domain"
)

// 每本相簿用全部字面前缀构建一个参考中心。同一张图命中多条前缀时只计一次。
// 只比较本人同目录第一层图片，未知归属的文件不计入中心。至少需要两个有效中心。
const suggestPrefixesSQL = `WITH rules AS MATERIALIZED (
 SELECT p.id, rtrim(p.conditions#>>'{directory,path}','/')||'/' AS dir,
   ARRAY(SELECT lower(f_unaccent(v)) FROM jsonb_array_elements_text(p.conditions#>'{fileName,values}') v WHERE v<>'') AS prefixes
 FROM fork_search_preset p
 WHERE p."userId"=$1 AND p.conditions - 'directory' - 'fileName'='{}'::jsonb
   AND p.conditions#>>'{fileName,operator}'='startsWith'
   AND p.conditions#>>'{fileName,values,0}'<>''
   AND jsonb_typeof(p.conditions#>'{fileName,values}')='array'
   AND p.conditions#>>'{directory,path}' LIKE '/%'
   AND p.conditions#>>'{directory,path}' NOT LIKE '/**/%'
), siblings AS MATERIALIZED (
 SELECT r.* FROM rules r JOIN rules seed ON r.dir=seed.dir WHERE seed.id=$2
), photos AS MATERIALIZED (
 SELECT a.id,lower(f_unaccent(a."originalFileName")) AS name
 FROM asset a JOIN siblings seed ON seed.id=$2
 WHERE a."ownerId"=$1 AND a.visibility='timeline' AND a.type='IMAGE' AND a."deletedAt" IS NULL
 AND starts_with(a."originalPath",seed.dir)
 AND strpos(substr(a."originalPath",length(seed.dir)+1),'/')=0
), matched AS MATERIALIZED (
 SELECT p.id,r.id AS preset FROM photos p JOIN siblings r
 ON EXISTS(SELECT FROM unnest(r.prefixes) v WHERE starts_with(p.name,v))
), centers AS MATERIALIZED (
 SELECT m.preset,avg(s.embedding) AS center
 FROM matched m JOIN smart_search s ON s."assetId"=m.id GROUP BY m.preset
), candidates AS (
 SELECT p.id,s.embedding FROM photos p JOIN smart_search s ON s."assetId"=p.id
 WHERE p.id=ANY($3::uuid[]) AND NOT EXISTS(SELECT FROM matched m WHERE m.id=p.id)
)
SELECT c.id::text, best.ids[1]::text, best.scores[1], best.scores[1]-best.scores[2]
FROM candidates c
CROSS JOIN LATERAL (
 SELECT array_agg(preset ORDER BY score DESC,preset) AS ids,array_agg(score ORDER BY score DESC,preset) AS scores
 FROM (
   SELECT preset,1-(center <=> c.embedding) AS score FROM centers
   WHERE (center <=> c.embedding) BETWEEN 0 AND 2
   ORDER BY score DESC,preset LIMIT 2
 ) top_two
) best
WHERE best.scores[2] IS NOT NULL
ORDER BY c.id`

func (s *MediaStore) SuggestPrefixes(parent context.Context, user, preset string, ids []string) ([]domain.PrefixSuggestion, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	rows, err := s.pool.Query(ctx, suggestPrefixesSQL, user, preset, ids)
	if err == nil {
		var items []domain.PrefixSuggestion
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[domain.PrefixSuggestion])
		if err == nil {
			return items, nil
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "42883") {
		return nil, &domain.Fault{Kind: domain.Unavailable, Message: "Image matching unavailable"}
	}
	return nil, err
}
