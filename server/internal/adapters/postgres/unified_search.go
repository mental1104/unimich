package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
	"unicode/utf8"
)

func (s *MediaStore) unifiedBase(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest) (searchSQL, error) {
	if q.IsStructured {
		return s.portraitConditions(ctx, user, q.Structured)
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
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('public.fork_video_transcript_current') IS NOT NULL`).Scan(&s.speechIndexed); err != nil {
		return err
	}
	return s.pool.QueryRow(ctx, `SELECT to_regprocedure('public.fork_search_short_grams_v1(text)') IS NOT NULL AND (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE i.indisvalid AND c.relname=ANY($1::text[]))=6`, []string{"fork_unified_description_trgm_idx", "fork_unified_path_trgm_idx", "fork_unified_description_short_idx", "fork_unified_filename_short_idx", "fork_unified_path_short_idx", "fork_unified_ocr_short_idx"}).Scan(&s.unifiedIndexed)
}

type unifiedRoute struct {
	table, column, id, term string
	short, ocr, speech      bool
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
	if s.speechIndexed {
		routes = append(routes, unifiedRoute{table: "fork_video_transcript_current vt", column: "vt.text", id: `vt."assetId"`, term: normalized, speech: true})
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
	if r.speech {
		return `EXISTS(SELECT 1 FROM fork_video_transcript_current vt WHERE vt."assetId"=asset.id AND ` + predicate + `)`
	}
	if r.ocr {
		return `EXISTS(SELECT 1 FROM ocr_search o WHERE o."assetId"=asset.id AND ` + predicate + `)`
	}
	return predicate
}
func (r unifiedRoute) match(b *searchSQL) string {
	if r.speech {
		return r.scan(b)
	}
	return r.wrap(r.predicate(b))
}

// 热门词按资产ID有序读取到limit即止，不让GIN把数十万命中先读出再排序。
func (r unifiedRoute) scan(b *searchSQL) string {
	return r.wrap("strpos(lower(public.f_unaccent(" + r.column + "))," + b.bind(r.term) + "::text)>0")
}

// 有界候选/详情已经按ID定位，排除文字使用简单包含判断，避免为几百行构造完整短词gram数组。
func (s *MediaStore) unifiedMatches(ctx context.Context, b *searchSQL, text string) ([]string, error) {
	routes, e := s.unifiedRoutes(ctx, text)
	if e != nil {
		return nil, e
	}
	matches := make([]string, 0, len(routes))
	for _, route := range routes {
		matches = append(matches, route.scan(b))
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
	base, e := s.unifiedBase(ctx, user, elevated, q)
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

// UnifiedCandidates 只对有限近邻候选应用完整筛选；扩大候选池时已发布顺序由Valkey保留。
// MATERIALIZED使LIMIT位于权限/文本过滤之前，避免稀疏条件触发全量距离排序。
func (s *MediaStore) UnifiedCandidates(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, embedding string, limit int64) (domain.UnifiedCandidates, error) {
	out := domain.UnifiedCandidates{Candidates: limit}
	if limit < 1 || limit > 1100001 {
		return out, errors.New("search candidate capacity exceeded")
	}
	b, e := s.unifiedBase(ctx, user, elevated, q)
	if e != nil {
		return out, e
	}
	matches, e := s.unifiedMatches(ctx, &b, *q.Query)
	if e != nil {
		return out, e
	}
	b.conditions = append(b.conditions, "NOT("+unifiedTextUnion(matches)+")")
	vector := b.bind(embedding)
	bound := b.bind(limit)
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	// probes沿用已有智能搜索的单层索引设置。
	if _, e = tx.Exec(ctx, "SET LOCAL vchordrq.probes=1; SET LOCAL enable_seqscan=off; SET LOCAL statement_timeout='5s'"); e != nil {
		return out, e
	}
	sql := `WITH candidates AS MATERIALIZED (SELECT "assetId",embedding<=>` + vector + `::vector AS distance FROM smart_search ORDER BY embedding<=>` + vector + `::vector LIMIT ` + bound + `), eligible AS (SELECT asset.id,c.distance FROM candidates c JOIN asset ON asset.id=c."assetId" LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + `) SELECT ARRAY(SELECT id::text FROM eligible ORDER BY distance,id),(SELECT count(*) FROM candidates)`
	var count int64
	if e = tx.QueryRow(ctx, sql, b.args...).Scan(&out.IDs, &count); e != nil {
		return out, e
	}
	out.Complete = count < limit
	if !out.Complete && limit == 1100001 {
		return out, errors.New("search candidate capacity exceeded")
	}
	return out, tx.Commit(ctx)
}

// UnifiedItems 每页重新限定当前权限，防止旧会话缓存延长共享或锁定权限；详情/EXIF/stack均批量读取。
func (s *MediaStore) UnifiedItems(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, ids []string, semantic bool) ([]domain.AssetDetail, error) {
	result := []domain.AssetDetail{}
	if len(ids) == 0 {
		return result, nil
	}
	b, e := s.unifiedBase(ctx, user, elevated, q)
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

// UnifiedLatestText 为展示封面读取最新文字匹配，复用同一授权与字段匹配，不创建语义搜索任务。
func (s *MediaStore) UnifiedLatestText(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest) (*string, error) {
	b, e := s.unifiedBase(ctx, user, elevated, q)
	if e != nil {
		return nil, e
	}
	matches, e := s.unifiedMatches(ctx, &b, *q.Query)
	if e != nil {
		return nil, e
	}
	b.conditions = append(b.conditions, "("+unifiedTextUnion(matches)+")")
	var id string
	e = s.pool.QueryRow(ctx, `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+strings.Join(b.conditions, " AND ")+` ORDER BY asset."fileCreatedAt" DESC,asset.id DESC LIMIT 1`, b.args...).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &id, nil
}

// UnifiedShuffleBase 只读取已授权文字命中或参考图近邻的 ID，详情留到翻页时再读取。
func (s *MediaStore) UnifiedShuffleBase(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, embedding string) ([]string, error) {
	b, e := s.unifiedBase(ctx, user, elevated, q)
	if e != nil {
		return nil, e
	}
	from := ` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`
	order := ""
	if q.AssetID != nil {
		from += ` JOIN smart_search ON smart_search."assetId"=asset.id`
		order = " ORDER BY smart_search.embedding <=> " + b.bind(embedding) + "::vector,asset.id"
	} else {
		matches, e := s.unifiedMatches(ctx, &b, *q.Query)
		if e != nil {
			return nil, e
		}
		b.conditions = append(b.conditions, "("+unifiedTextUnion(matches)+")")
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "SET LOCAL vchordrq.probes=1; SET LOCAL statement_timeout='30s'"); e != nil {
		return nil, e
	}
	rows, e := tx.Query(ctx, "SELECT asset.id::text"+from+" WHERE "+strings.Join(b.conditions, " AND ")+order+" LIMIT 1100001", b.args...)
	if e != nil {
		return nil, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	return ids, tx.Commit(ctx)
}
