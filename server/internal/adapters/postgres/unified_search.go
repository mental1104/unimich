package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
	"unicode/utf8"
)

func unifiedBase(user string, elevated bool, q domain.SmartSearchRequest) (searchSQL, error) {
	if q.IsStructured {
		return structuredSearchConditions(user, q.Structured)
	}
	legacy := q.Legacy
	legacy.WithEXIF = false // 返回EXIF是装配选项，不能让尚未提取EXIF的文件从统一搜索消失。
	return legacySearchConditions(user, elevated, legacy, true)
}
func unifiedSize(q domain.SmartSearchRequest) int64 {
	if q.IsStructured {
		return q.Structured.Size
	}
	return q.Legacy.Size
}

// unifiedMatches 各渠道均为字面包含；百分号/下划线不变成通配符，OCR沿原入库分词形式匹配。
// ConfigureUnifiedSearch只探测已安装的可选索引，不执行DDL。缺少时保留可工作的兼容查询。
func (s *MediaStore) ConfigureUnifiedSearch(ctx context.Context) error {
	return s.pool.QueryRow(ctx, `SELECT to_regprocedure('public.fork_search_short_grams_v1(text)') IS NOT NULL AND (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE i.indisvalid AND c.relname=ANY($1::text[]))=6`, []string{"fork_unified_description_trgm_idx", "fork_unified_path_trgm_idx", "fork_unified_description_short_idx", "fork_unified_filename_short_idx", "fork_unified_path_short_idx", "fork_unified_ocr_short_idx"}).Scan(&s.unifiedIndexed)
}

type unifiedRoute struct {
	table, column, id, term string
	short, ocr              bool
}

func (s *MediaStore) unifiedRoutes(ctx context.Context, text string) ([]unifiedRoute, error) {
	normalized, ocr := text, searchTokens(text)
	if e := s.pool.QueryRow(ctx, `SELECT lower(public.f_unaccent($1::text)),lower(public.f_unaccent($2::text))`, text, ocr).Scan(&normalized, &ocr); e != nil {
		return nil, e
	}
	routes := []unifiedRoute{
		{table: "asset_exif", column: "asset_exif.description", id: `asset_exif."assetId"`, term: normalized},
		{table: "asset", column: `asset."originalFileName"`, id: "asset.id", term: normalized},
		{table: "asset", column: `asset."originalPath"`, id: "asset.id", term: normalized},
		{table: "ocr_search o", column: "o.text", id: `o."assetId"`, term: ocr, ocr: true},
	}
	for i := range routes {
		n := utf8.RuneCountInString(routes[i].term)
		routes[i].short = s.unifiedIndexed && n > 0 && n <= 2
	}
	return routes, nil
}
func (r unifiedRoute) predicate(b *searchSQL) string {
	if r.short {
		return "public.fork_search_short_grams_v1(" + r.column + ") @> ARRAY[" + b.bind(r.term) + "::text]"
	}
	return b.lexicalContains(r.column, r.term)
}
func (r unifiedRoute) wrap(predicate string) string {
	if r.ocr {
		return `EXISTS(SELECT 1 FROM ocr_search o WHERE o."assetId"=asset.id AND ` + predicate + `)`
	}
	return predicate
}
func (r unifiedRoute) match(b *searchSQL) string { return r.wrap(r.predicate(b)) }

// 热门词按资产ID有序读取到limit即止，不让GIN把数十万命中先读出再排序。
func (r unifiedRoute) scan(b *searchSQL) string {
	return r.wrap("strpos(lower(public.f_unaccent(" + r.column + "))," + b.bind(r.term) + "::text)>0")
}
func (s *MediaStore) unifiedMatches(ctx context.Context, b *searchSQL, text string) ([]string, error) {
	routes, e := s.unifiedRoutes(ctx, text)
	if e != nil {
		return nil, e
	}
	matches := []string{}
	for _, route := range routes {
		matches = append(matches, route.match(b))
	}
	return matches, nil
}
func unifiedTextUnion(matches []string) string {
	parts := make([]string, len(matches))
	for i, match := range matches {
		parts[i] = "coalesce(" + match + ",false)"
	}
	return strings.Join(parts, " OR ")
}

// UnifiedText 的探测上限只选择查询计划，不是结果截断：不足4097项时探测已包含全部候选，
// 达到上限则回到完整授权范围按ID扫描。更高渠道始终排除，页内最多取size+1，不做全量COUNT/OFFSET。
func (s *MediaStore) UnifiedText(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, after domain.UnifiedPosition) (domain.UnifiedTextPage, error) {
	base, e := unifiedBase(user, elevated, q)
	if e != nil {
		return domain.UnifiedTextPage{}, e
	}
	routes, e := s.unifiedRoutes(ctx, *q.Query)
	if e != nil {
		return domain.UnifiedTextPage{}, e
	}
	type hit struct {
		ID   string
		Rank int
	}
	hits := []hit{}
	size := unifiedSize(q)
	for index, route := range routes {
		rank := 4 - index
		if rank > after.Rank {
			continue
		}
		probe := searchSQL{}
		predicate := route.predicate(&probe)
		if rank == after.Rank && after.AfterID != "" {
			predicate += " AND " + route.id + ">" + probe.bind(after.AfterID) + "::uuid"
		}
		rows, err := s.pool.Query(ctx, "SELECT "+route.id+"::text FROM "+route.table+" WHERE "+predicate+" LIMIT 4097", probe.args...)
		if err != nil {
			return domain.UnifiedTextPage{}, err
		}
		candidates, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return domain.UnifiedTextPage{}, err
		}
		if len(candidates) == 0 {
			continue
		}
		b := searchSQL{args: append([]any{}, base.args...), conditions: append([]string{}, base.conditions...)}
		if len(candidates) < 4097 {
			b.conditions = append(b.conditions, "asset.id=ANY("+b.bind(candidates)+"::uuid[])", route.match(&b))
		} else {
			b.conditions = append(b.conditions, route.scan(&b))
		}
		for _, higher := range routes[:index] {
			b.conditions = append(b.conditions, "NOT coalesce("+higher.match(&b)+",false)")
		}
		if len(hits) > 0 {
			seen := make([]string, len(hits))
			for i, row := range hits {
				seen[i] = row.ID
			}
			b.conditions = append(b.conditions, "asset.id<>ALL("+b.bind(seen)+"::uuid[])")
		}
		if rank == after.Rank && after.AfterID != "" {
			b.conditions = append(b.conditions, "asset.id>"+b.bind(after.AfterID)+"::uuid")
		}
		sql := `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + ` ORDER BY asset.id LIMIT ` + b.bind(size+1-int64(len(hits)))
		rows, err = s.pool.Query(ctx, sql, b.args...)
		if err != nil {
			return domain.UnifiedTextPage{}, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return domain.UnifiedTextPage{}, err
		}
		for _, id := range ids {
			hits = append(hits, hit{ID: id, Rank: rank})
		}
		if int64(len(hits)) > size {
			break
		}
	}
	result := domain.UnifiedTextPage{HasNext: int64(len(hits)) > size, Last: after}
	if result.HasNext {
		hits = hits[:size]
	}
	for _, row := range hits {
		result.IDs = append(result.IDs, row.ID)
		result.Last = domain.UnifiedPosition{Rank: row.Rank, AfterID: row.ID}
	}
	return result, nil
}

// UnifiedSnapshot 一条只读SELECT固定本次召回顺序；只由有界后台工作者执行，不长期持有跨请求事务。
// 快照显式按完整距离表达式(+0.0)排序，避免VectorChord把排序替换成有限probes的ANN扫描。
// 这仅在有界后台任务执行一次，不改变其他搜索的索引/规划器设置。
func (s *MediaStore) UnifiedSnapshot(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, embedding string, emit func(string) error) error {
	b, e := unifiedBase(user, elevated, q)
	if e != nil {
		return e
	}
	routes, e := s.unifiedRoutes(ctx, *q.Query)
	if e != nil {
		return e
	}
	// 字面命中先利用渠道索引计算一次；避免在每个向量行上反复反查OCR/执行unaccent。
	literal := make([]string, 0, len(routes))
	for _, route := range routes {
		literal = append(literal, "SELECT "+route.id+" AS id FROM "+route.table+" WHERE "+route.predicate(&b))
	}
	b.conditions = append(b.conditions, "NOT EXISTS(SELECT 1 FROM text_ids WHERE text_ids.id=asset.id)")
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "SET LOCAL enable_indexscan=off; SET LOCAL enable_indexonlyscan=off; SET LOCAL max_parallel_workers_per_gather=0; SET LOCAL statement_timeout='90s'"); e != nil {
		return e
	}
	sql := `WITH text_ids AS MATERIALIZED (` + strings.Join(literal, " UNION ") + `) SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id JOIN smart_search s ON s."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + ` ORDER BY (s.embedding<=>` + b.bind(embedding) + `::vector)+0.0,asset.id`
	rows, e := tx.Query(ctx, sql, b.args...)
	if e != nil {
		return e
	}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		if e = emit(id); e != nil {
			rows.Close()
			return e
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// UnifiedItems 每页重新限定当前权限，防止旧会话缓存延长共享或锁定权限；详情/EXIF/stack均批量读取。
func (s *MediaStore) UnifiedItems(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, ids []string, semantic bool) ([]domain.AssetDetail, error) {
	result := []domain.AssetDetail{}
	if len(ids) == 0 {
		return result, nil
	}
	b, e := unifiedBase(user, elevated, q)
	if e != nil {
		return nil, e
	}
	b.conditions = append(b.conditions, "asset.id=ANY("+b.bind(ids)+"::uuid[])")
	if semantic {
		matches, e := s.unifiedMatches(ctx, &b, *q.Query)
		if e != nil {
			return nil, e
		}
		b.conditions = append(b.conditions, "NOT("+unifiedTextUnion(matches)+")")
	}
	rows, e := s.pool.Query(ctx, `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+strings.Join(b.conditions, " AND "), b.args...)
	if e != nil {
		return nil, e
	}
	allowed, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	if len(allowed) == 0 {
		return result, nil
	}
	return s.unifiedDetails(ctx, ids, allowed, q)
}
func (s *MediaStore) unifiedDetails(ctx context.Context, order, allowed []string, q domain.SmartSearchRequest) ([]domain.AssetDetail, error) {
	assets, e := s.q.UnifiedAssetDetails(ctx, allowed)
	if e != nil {
		return nil, e
	}
	byID := map[string]domain.AssetDetail{}
	stackIDs := []string{}
	for _, row := range assets {
		byID[row.ID] = assetReadModel(row)
		if row.StackId != nil {
			stackIDs = append(stackIDs, *row.StackId)
		}
	}
	exif := q.Legacy.WithEXIF
	if q.IsStructured {
		exif = q.Structured.WithEXIF
	}
	if exif {
		rows, err := s.q.UnifiedAssetEXIF(ctx, allowed)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			item := byID[row.AssetId]
			item.EXIF = assetEXIFModel(sqlcgen.AssetEXIFRow(row))
			byID[row.AssetId] = item
		}
	}
	if len(stackIDs) > 0 {
		rows, err := s.q.UnifiedAssetStacks(ctx, stackIDs)
		if err != nil {
			return nil, err
		}
		stacks := map[string]*domain.AssetStack{}
		for _, row := range rows {
			stacks[row.ID] = &domain.AssetStack{ID: row.ID, PrimaryID: row.PrimaryAssetId, Count: row.Count}
		}
		for _, row := range assets {
			if row.StackId != nil {
				item := byID[row.ID]
				item.Stack = stacks[*row.StackId]
				byID[row.ID] = item
			}
		}
	}
	result := make([]domain.AssetDetail, 0, len(allowed))
	for _, id := range order {
		if item, ok := byID[id]; ok {
			result = append(result, item)
		}
	}
	return result, nil
}
