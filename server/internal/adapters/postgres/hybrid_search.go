package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
	"unicode/utf16"
)

// HybridRanker 只拥有字面/向量查询组装，借用原媒体 store 和同版 Unicode 工具，不修改资产、向量或索引。
type HybridRanker struct {
	media   *MediaStore
	unicode ports.SearchUnicode
}

// NewHybridRanker 借用 media/unicode，资源生命周期仍由应用装配层管理。
func NewHybridRanker(media *MediaStore, unicode ports.SearchUnicode) *HybridRanker {
	return &HybridRanker{media: media, unicode: unicode}
}

// HybridSearchLegacy 在 ctx 下保持原旧式用户宇宙（即使提供相册），再对 plan/embedding 排名。
func (s *HybridRanker) HybridSearchLegacy(ctx context.Context, userID string, elevated bool, q domain.MetadataSearch, embedding string, plan domain.HybridSearchPlan) (domain.SearchPage, error) {
	b, e := legacySearchConditions(userID, elevated, q, true)
	if e != nil {
		return domain.SearchPage{}, e
	}
	return s.rank(ctx, userID, b, embedding, plan, q.Size, (q.Page-1)*q.Size, searchResultOptions{EXIF: q.WithEXIF, Stack: true})
}

// HybridSearchStructured 在 ctx 下复用已授权 q 的原分支范围，不增加旧回收站默认过滤或候选数量截断。
func (s *HybridRanker) HybridSearchStructured(ctx context.Context, userID string, q domain.StructuredSearch, embedding string, plan domain.HybridSearchPlan) (domain.SearchPage, error) {
	b, e := s.media.portraitConditions(ctx, userID, q)
	if e != nil {
		return domain.SearchPage{}, e
	}
	return s.rank(ctx, userID, b, embedding, plan, q.Size, q.Offset, searchResultOptions{EXIF: q.WithEXIF, Stack: q.Browse.Order != ""})
}

// lexicalContains 仅对内部固定 column 构造字面包含，term 中的百分号/下划线/反斜杠不作为 LIKE 通配符。
func (b *searchSQL) lexicalContains(column, term string) string {
	pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term) + "%"
	return "f_unaccent(" + column + ") ILIKE f_unaccent(" + b.bind(pattern) + ")"
}

// lexicalMask 为同组词位 matches 生成八位覆盖率，重复渠道使用 bit_or 合并，不靠命中行数提高覆盖率。
func (b *searchSQL) lexicalMask(matches []string) string {
	parts := make([]string, 0, len(matches))
	for index, match := range matches {
		parts = append(parts, "CASE WHEN ("+match+") THEN "+b.bind(1<<index)+" ELSE 0 END")
	}
	return "(" + strings.Join(parts, " + ") + ")"
}

// lexicalFields 为固定 columns 与同词 aliases 生成任意匹配，不接受来自请求的 SQL 标识符。
func (b *searchSQL) lexicalFields(columns, aliases []string) string {
	parts := []string{}
	for _, column := range columns {
		for _, alias := range aliases {
			parts = append(parts, b.lexicalContains(column, alias))
		}
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// placeGroups 在 ctx/tx 下读取原 GeoNames 索引候选，每词最多八个；名称小写与原 JS 相同，不做 NFKC 或翻译。
func (s *HybridRanker) placeGroups(ctx context.Context, tx pgx.Tx, plan domain.HybridSearchPlan) ([][]string, error) {
	names := []string{}
	lengths := make([]int, len(plan.Terms))
	for index, term := range plan.Terms {
		if len(utf16.Encode([]rune(term.Text))) < 2 {
			continue
		}
		rows, e := tx.Query(ctx, `SELECT name FROM geodata_places WHERE (f_unaccent(name) %>> $1 OR f_unaccent("alternateNames") %>> $1)AND(lower(f_unaccent(name))=$1 OR $1=ANY(string_to_array(lower(f_unaccent("alternateNames")),',')))ORDER BY id LIMIT 8`, term.Text)
		if e != nil {
			return nil, e
		}
		found, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			return nil, e
		}
		lengths[index] = len(found)
		names = append(names, found...)
	}
	lowered, e := s.unicode.Lower(ctx, names)
	if e != nil {
		return nil, e
	}
	groups := make([][]string, 0, len(plan.Terms))
	at := 0
	for index, term := range plan.Terms {
		all := append([]string{term.Text}, term.CountryNames...)
		all = append(all, lowered[at:at+lengths[index]]...)
		at += lengths[index]
		seen := map[string]bool{}
		group := []string{}
		for _, name := range all {
			if !seen[name] {
				group = append(group, name)
				seen[name] = true
			}
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// keywordSQL 为固定五个渠道产生实际字面候选，plan 仅来自原 Unicode 计划，最多八词。
func (b *searchSQL) keywordSQL(userID string, plan domain.HybridSearchPlan, places [][]string) string {
	if len(plan.Terms) == 0 {
		return `SELECT NULL::uuid AS id,0 AS mask,false AS complete,'' AS source WHERE false`
	}
	routes := []string{}
	plain := make([][]string, 0, len(plan.Terms))
	for _, term := range plan.Terms {
		plain = append(plain, []string{term.Text})
	}
	for _, route := range []struct {
		source, table, id string
		columns           []string
		groups            [][]string
	}{{"text", "asset_exif x", `x."assetId"`, []string{"x.description"}, plain}, {"place", "asset_exif x", `x."assetId"`, []string{"x.city", "x.state", "x.country"}, places}, {"file", "asset a", "a.id", []string{`a."originalFileName"`}, plain}} {
		matches := []string{}
		for _, aliases := range route.groups {
			matches = append(matches, b.lexicalFields(route.columns, aliases))
		}
		complete := b.lexicalFields(route.columns, []string{plan.Query})
		routes = append(routes, "SELECT "+route.id+" AS id,"+b.lexicalMask(matches)+" AS mask,"+complete+" AS complete,'"+route.source+"' AS source FROM "+route.table+" WHERE "+complete+" OR "+strings.Join(matches, " OR "))
	}
	ocrMatches := []string{}
	for _, term := range plan.Terms {
		ocrMatches = append(ocrMatches, b.lexicalContains("o.text", searchTokens(term.Text)))
	}
	ocrComplete := b.lexicalContains("o.text", searchTokens(plan.Query))
	routes = append(routes, `SELECT o."assetId" AS id,`+b.lexicalMask(ocrMatches)+" AS mask,"+ocrComplete+" AS complete,'ocr' AS source FROM ocr_search o WHERE "+ocrComplete+" OR "+strings.Join(ocrMatches, " OR "))
	if userID != "" {
		matches := []string{}
		for _, term := range plan.Terms {
			matches = append(matches, b.lexicalContains("p.name", term.Text))
		}
		complete := b.lexicalContains("p.name", plan.Query)
		routes = append(routes, `SELECT f."assetId" AS id,`+b.lexicalMask(matches)+" AS mask,"+complete+` AS complete,'person' AS source FROM person p JOIN asset_face f ON f."personGroupId"=p."personGroupId" WHERE p."ownerId"=`+b.bind(userID)+`::uuid AND NOT p."isHidden" AND f."deletedAt" IS NULL AND f."isVisible" AND (`+complete+" OR "+strings.Join(matches, " OR ")+")")
	}
	return strings.Join(routes, " UNION ALL ")
}

// rank 在同一原查询事务内优先完整命中/词覆盖/渠道优先级/渠道数/ID，再补原向量尾部。
// base 必须来自既有范围构造器；候选与向量尾部使用独立绑定数组，禁止把未使用位置参数传给下一条 SQL。
func (s *HybridRanker) rank(ctx context.Context, userID string, base searchSQL, embedding string, plan domain.HybridSearchPlan, size, offset int64, options searchResultOptions) (domain.SearchPage, error) {
	tx, e := s.media.pool.Begin(ctx)
	if e != nil {
		return domain.SearchPage{}, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "SET LOCAL vchordrq.probes = 1"); e != nil {
		return domain.SearchPage{}, e
	}
	places, e := s.placeGroups(ctx, tx, plan)
	if e != nil {
		return domain.SearchPage{}, e
	}
	eligible := `SELECT asset.id FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(base.conditions, " AND ")
	b := searchSQL{args: append([]any{}, base.args...)}
	keywords := b.keywordSQL(userID, plan, places)
	order := `complete DESC,bit_count(mask::bit(8)) DESC,priority DESC,sources DESC,id`
	statement := `WITH lexical AS MATERIALIZED(SELECT e.id,bit_or(m.mask)AS mask,bool_or(coalesce(m.complete,false))AS complete,count(DISTINCT m.source)AS sources,max(CASE WHEN m.source IN('person','text')THEN 3 WHEN m.source='ocr'THEN 2 ELSE 1 END)AS priority FROM(` + keywords + `)m JOIN(` + eligible + `)e ON e.id=m.id GROUP BY e.id),literal_page AS MATERIALIZED(SELECT id,complete,mask,priority,sources FROM lexical ORDER BY ` + order + ` LIMIT ` + b.bind(size+1) + ` OFFSET ` + b.bind(offset) + `)SELECT(SELECT count(*)::int FROM lexical),ARRAY(SELECT id FROM literal_page ORDER BY ` + order + `),CASE WHEN(SELECT count(*)FROM literal_page)<=` + b.bind(size) + ` THEN ARRAY(SELECT id FROM lexical)ELSE'{}'::uuid[] END`
	var total int64
	var ids, excluded []string
	if e = tx.QueryRow(ctx, statement, b.args...).Scan(&total, &ids, &excluded); e != nil {
		return domain.SearchPage{}, e
	}
	if int64(len(ids)) <= size {
		tail := searchSQL{args: append([]any{}, base.args...)}
		exclusion := ""
		if len(excluded) > 0 {
			exclusion = ` AND e.id<>ALL(` + tail.bind(excluded) + `::uuid[])`
		}
		skip := offset - total
		if skip < 0 {
			skip = 0
		}
		statement := `SELECT e.id::text FROM(` + eligible + `)e JOIN smart_search s ON s."assetId"=e.id WHERE true` + exclusion + ` ORDER BY s.embedding<=>` + tail.bind(embedding) + `::vector,e.id LIMIT ` + tail.bind(size+1-int64(len(ids))) + ` OFFSET ` + tail.bind(skip)
		rows, e := tx.Query(ctx, statement, tail.args...)
		if e != nil {
			return domain.SearchPage{}, e
		}
		more, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			return domain.SearchPage{}, e
		}
		ids = append(ids, more...)
	}
	if e = tx.Commit(ctx); e != nil {
		return domain.SearchPage{}, e
	}
	result := domain.SearchPage{Offset: offset, HasNext: int64(len(ids)) > size}
	if result.HasNext {
		ids = ids[:size]
	}
	result.Items, e = s.media.searchItems(ctx, userID, ids, options)
	if e != nil {
		return result, fmt.Errorf("hybrid asset hydration failed: %w", e)
	}
	return result, nil
}
