package postgres

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
)

// 维度与指标仅使用固定 SQL 片段。时区、过滤条件、分桶边界全部绑定。
var aggregateDimensions = map[string]string{
	"year": "extract(year from localday)::int", "month": "to_char(localday,'YYYY-MM')", "day": "to_char(localday,'YYYY-MM-DD')",
	"type": "media", "make": "make", "model": "model", "lensModel": "lens", "extension": "ext",
	"city": "city", "country": "country", "focalLength": "focal", "fNumber": "aperture", "iso": "iso", "exposureTime": "shutter", "rating": "rating",
}
var aggregateMeasures = map[string]string{
	"count": "count(*)", "totalSize": "sum(bytes)::bigint", "missingSize": "count(*)-count(bytes)",
	"distinctDays": "count(distinct localday)", "favoriteCount": "count(*) filter(where favorite)",
	"favoriteRate": "round(avg(favorite::int),6)::float8",
	"rawJpegPairs": "count(*) filter(where paired and pair_rank=1)",
	"burstGroups":  "count(*) filter(where burst_size>1 and burst_rank=1)",
	"captureCount": "count(distinct (owner,model,coalesce(burst,id::text))) filter(where not paired or pair_rank=1)",
}

func aggregateBucket(b *searchSQL, column string, edges []float64) string {
	parts := []string{"CASE WHEN " + column + " IS NULL THEN NULL"}
	label := ""
	for i, edge := range edges {
		n := strconv.FormatFloat(edge, 'f', -1, 64)
		interval := "<" + n
		if i > 0 {
			interval = "[" + label + "," + n + ")"
		}
		parts = append(parts, "WHEN "+column+" < "+b.bind(edge)+"::float8 THEN "+b.bind(interval)+"::text")
		label = n
	}
	return strings.Join(parts, " ") + " ELSE " + b.bind(">="+label) + "::text END"
}

func aggregateSQL(user string, q domain.AggregateQuery) (string, []any, error) {
	// 复用旧统计的伙伴关系、删除过滤和账号边界。归档只能显式加入本人的记录。
	b, err := legacySearchConditions(user, false, domain.MetadataSearch{}, true)
	if err != nil {
		return "", nil, err
	}
	own := `asset."ownerId"=` + b.bind(user) + "::uuid"
	visibility := `asset.visibility='timeline'`
	if q.IncludeArchived {
		visibility = "(" + visibility + " OR (" + own + " AND asset.visibility='archive'))"
	}
	b.conditions = append(b.conditions, visibility)
	switch q.Scope {
	case "owner":
		b.conditions = append(b.conditions, own)
	case "shared":
		b.conditions = append(b.conditions, "NOT ("+own+")")
	}
	if q.After != nil {
		b.conditions = append(b.conditions, `asset."fileCreatedAt">=`+b.bind(*q.After))
	}
	if q.Before != nil {
		b.conditions = append(b.conditions, `asset."fileCreatedAt"<`+b.bind(*q.Before))
	}
	favorite := "(" + own + ` AND asset."isFavorite")`
	if q.Favorite != nil {
		b.conditions = append(b.conditions, favorite+"="+b.bind(*q.Favorite))
	}
	ext := `lower(substring(asset."originalFileName" from '[.]([a-zA-Z0-9]{1,16})$'))`
	for _, filter := range [][2]string{{"asset.type", q.Type}, {"asset_exif.model", q.Model}, {`asset_exif."lensModel"`, q.Lens}, {ext, strings.ToLower(strings.TrimPrefix(q.Extension, "."))}} {
		if filter[1] != "" {
			b.conditions = append(b.conditions, filter[0]+"="+b.bind(filter[1]))
		}
	}
	if q.ExcludeScreenshots {
		for _, k := range []string{"forkIphoneScreenshot", "forkIpadScreenshot", "isSwitchScreenshot"} {
			predicate, _ := mediaSearchPredicate(k, "")
			b.conditions = append(b.conditions, "NOT ("+predicate+")")
		}
		b.conditions = append(b.conditions, `asset."originalFileName" !~* '^(screenshot|screen shot|截屏|屏幕快照|屏幕截图)'`)
	}
	sql := `WITH src AS (SELECT asset.id,asset."ownerId" AS owner,asset.type AS media,asset."fileCreatedAt" AS taken,
 (asset."fileCreatedAt" AT TIME ZONE ` + b.bind(q.Timezone) + `::text)::date AS localday,` + favorite + ` AS favorite,` + ext + ` AS ext,
 lower(regexp_replace(asset."originalFileName",'[.][^.]+$','')) AS stem,
 asset_exif."fileSizeInByte" AS bytes,asset_exif.make,asset_exif.model,asset_exif."lensModel" AS lens,
 asset_exif."focalLength" AS focal,asset_exif."fNumber" AS aperture,asset_exif.iso,asset_exif."exposureTime" AS shutter,
 asset_exif.city,asset_exif.country,asset_exif.rating,nullif(asset_exif."autoStackId",'') AS burst
 FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + ")"
	source := "src"
	// 仅同账号、同型号、同拍摄时刻和同名且恰好一 RAW 一 JPEG 才归并，保留 RAW。
	if q.Deduplication == "rawJpeg" || slices.Contains(q.Metrics, "rawJpegPairs") || slices.Contains(q.Metrics, "captureCount") {
		sql += `, kinds AS (SELECT *, media='IMAGE' AND ext IN ('nef','nrw','cr2','cr3','arw','raf','dng','rw2','orf','pef','raw','srw','3fr','iiq','rwl','x3f') AS raw FROM src),
 pairs AS (SELECT *,count(*) OVER p=2 AND count(*) FILTER(WHERE raw) OVER p=1 AND count(*) FILTER(WHERE ext IN ('jpg','jpeg')) OVER p=1 AS paired,
 row_number() OVER (p ORDER BY raw DESC NULLS LAST,id) AS pair_rank FROM kinds WINDOW p AS (PARTITION BY owner,model,taken,stem))`
		source = "pairs"
	}
	if q.Deduplication == "burst" || slices.Contains(q.Metrics, "burstGroups") {
		sql += `, bursts AS (SELECT *,count(*) OVER g AS burst_size,row_number() OVER (g ORDER BY taken,id) AS burst_rank FROM ` + source + ` WINDOW g AS (PARTITION BY owner,model,coalesce(burst,id::text)))`
		source = "bursts"
	}
	var fields, positions []string
	for i, key := range q.GroupBy {
		expr, ok := aggregateDimensions[key]
		if !ok {
			return "", nil, fmt.Errorf("invalid dimension")
		}
		if key == q.BucketBy {
			expr = aggregateBucket(&b, expr, q.Boundaries)
		}
		fields = append(fields, expr)
		positions = append(positions, strconv.Itoa(i+1))
	}
	for _, key := range q.Metrics {
		expr, ok := aggregateMeasures[key]
		if !ok {
			return "", nil, fmt.Errorf("invalid metric")
		}
		fields = append(fields, expr)
	}
	sql += " SELECT " + strings.Join(fields, ",") + " FROM " + source
	switch q.Deduplication {
	case "rawJpeg":
		sql += " WHERE NOT paired OR pair_rank=1"
	case "burst":
		sql += " WHERE burst_rank=1"
	}
	if len(positions) > 0 {
		keys := strings.Join(positions, ",")
		sql += " GROUP BY " + keys + " ORDER BY count(*) DESC," + keys
	}
	return sql + " LIMIT " + b.bind(q.Limit+1) + " OFFSET " + b.bind(q.Offset), b.args, nil
}

func (s *MediaStore) SearchAggregate(ctx context.Context, user string, q domain.AggregateQuery) (domain.AggregateTable, error) {
	out := domain.AggregateTable{Columns: append(slices.Clone(q.GroupBy), q.Metrics...), Rows: [][]any{}, Timezone: q.Timezone, Scope: q.Scope, Deduplication: q.Deduplication}
	sql, args, err := aggregateSQL(user, q)
	if err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Rows) == q.Limit {
			next := q.Offset + q.Limit
			out.NextOffset = &next
			break
		}
		row, err := rows.Values()
		if err != nil {
			return out, err
		}
		out.Rows = append(out.Rows, row)
	}
	return out, rows.Err()
}
