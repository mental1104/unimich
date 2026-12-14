package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

func collectionBase(user string, q domain.CollectionSearch) searchSQL {
	b := searchSQL{conditions: []string{`asset."deletedAt" IS NULL`, `asset.type IN ('IMAGE','VIDEO')`}}
	viewer := b.bind(user)
	if q.AlbumIDs != nil {
		b.conditions = append(b.conditions, `asset.visibility IN ('timeline','archive')`, `EXISTS (SELECT 1 FROM album_asset aa JOIN album a ON a.id=aa."albumId" AND a."deletedAt" IS NULL JOIN album_user au ON au."albumId"=a.id WHERE aa."assetId"=asset.id AND au."userId"=`+viewer+` AND a.id=ANY(`+b.bind(q.AlbumIDs)+`::uuid[]))`)
		return b
	}
	// 仅跳过本账号关闭整理的智能相簿共享副本。子查询与资产无关，普通相簿仍独立排除。
	b.conditions = append(b.conditions, `asset.visibility='timeline'`, `asset."ownerId"=`+viewer, `NOT EXISTS (
 SELECT 1 FROM album_asset aa JOIN album a ON a.id=aa."albumId"
 WHERE aa."assetId"=asset.id AND a."deletedAt" IS NULL
 AND a.id::text NOT IN (
  SELECT m.value->>'albumId' FROM user_metadata m JOIN user_metadata k ON k."userId"=m."userId"
  AND k.key='`+keepPendingPrefix+`'||substr(m.key,length('`+sharePrefix+`')+1)
  WHERE m."userId"=`+viewer+` AND m.key LIKE '`+sharePrefix+`%' AND m.value->>'albumId' IS NOT NULL
 ))`)
	if len(q.ExcludedIDs) > 0 {
		b.conditions = append(b.conditions, "asset.id <> ALL("+b.bind(q.ExcludedIDs)+"::uuid[])")
	}
	return b
}

func addCollectionRules(b *searchSQL, q domain.CollectionSearch) error {
	// 未知的 EXIF 值不表示命中。每条规则内部取交集，任意一条命中即排除。
	for _, rule := range q.Legacy {
		if rule.Visibility != "" && rule.Visibility != "timeline" {
			continue
		}
		parts := []string{"true"}
		if rule.WithEXIF {
			parts = append(parts, `asset_exif."assetId" IS NOT NULL`)
		}
		for _, term := range rule.Terms {
			// 单个标签的命中只需判断成员关系，不对每张照片计数。
			if term.Field == "tagIds" && !term.Null && len(term.Values) == 1 {
				parts = append(parts, `asset.id IN (SELECT t."assetId" FROM tag_asset t JOIN tag_closure c ON c.id_descendant=t."tagId" WHERE c.id_ancestor=`+b.bind(term.Values[0])+"::uuid)")
				continue
			}
			part, e := b.legacyTerm(term, false)
			if e != nil {
				return e
			}
			if part != "" {
				parts = append(parts, "("+part+")")
			}
		}
		b.conditions = append(b.conditions, "("+strings.Join(parts, " AND ")+") IS NOT TRUE")
	}
	groups := map[prefixScope][]string{}
	var order []prefixScope
	for _, rule := range q.Structured {
		if key, values, ok := collectionPrefixes(rule); ok {
			if _, exists := groups[key]; !exists {
				order = append(order, key)
			}
			groups[key] = append(groups[key], values...)
			continue
		}
		top, e := b.structuredBranch(rule.Filter)
		if e != nil {
			return e
		}
		var alternatives []string
		for _, branch := range rule.Or {
			part, e := b.structuredBranch(branch)
			if e != nil {
				return e
			}
			alternatives = append(alternatives, part)
		}
		if len(alternatives) > 0 {
			top += " AND (" + strings.Join(alternatives, " OR ") + ")"
		}
		b.conditions = append(b.conditions, "("+top+") IS NOT TRUE")
	}
	for _, key := range order {
		var terms []string
		if key.media != "" {
			terms = append(terms, "asset.type="+b.bind(key.media))
		}
		if key.make != "" {
			terms = append(terms, "asset_exif.make="+b.bind(key.make))
		}
		column := `asset."originalPath"`
		if key.directory != "" {
			column = `asset."originalFileName"`
			if b.pendingBase > 0 {
				terms = append(terms, "pending_text.path LIKE lower(f_unaccent("+b.bind(key.directory)+"::text)||'%')")
			} else {
				terms = append(terms, `f_unaccent(asset."originalPath") ILIKE (f_unaccent(`+b.bind(key.directory)+"::text)||'%')")
			}
		}
		if b.pendingBase > 0 {
			terms = append(terms, b.pendingText(column)+" LIKE ANY (ARRAY(SELECT lower(f_unaccent(p))||'%' FROM unnest("+b.bind(groups[key])+"::text[]) AS prefixes(p)))")
		} else {
			terms = append(terms, "f_unaccent("+column+") ILIKE ANY (ARRAY(SELECT f_unaccent(p)||'%' FROM unnest("+b.bind(groups[key])+"::text[]) AS prefixes(p)))")
		}
		b.conditions = append(b.conditions, "("+strings.Join(terms, " AND ")+") IS NOT TRUE")
	}
	return nil
}

func collectionConditions(user string, q domain.CollectionSearch) (searchSQL, error) {
	b := collectionBase(user, q)
	if after := q.SuggestionAfter; after != nil {
		b.conditions = append(b.conditions, `(asset."fileCreatedAt", asset.id) < (`+b.bind(after.TakenAt)+`::timestamptz, `+b.bind(after.ID)+`::uuid)`)
	}
	if q.AlbumIDs != nil {
		b.filterRatings(q.AlbumRatings)
		return b, nil
	}
	b.pendingBase = len(b.conditions)
	err := addCollectionRules(&b, q)
	return b, err
}

// 待整理展开多条规则时，复用同一行的去重音和大小写折叠结果。OFFSET 0 防止子查询被内联。
func (b *searchSQL) pendingText(column string) string {
	b.needsPendingText = true
	if column == `asset."originalPath"` {
		return "pending_text.path"
	}
	return "pending_text.name"
}

func collectionFrom(from string, b *searchSQL, page bool) string {
	if b.needsPendingText {
		from += ` CROSS JOIN LATERAL (SELECT lower(f_unaccent(asset."originalPath")) AS path, lower(f_unaccent(asset."originalFileName")) AS name OFFSET 0) pending_text`
	}
	// 先按索引顺序取候选，逐行检查排除规则。避免大量 CASE 使优化器低估行数，改为全量计算后排序。
	if page && b.pendingBase > 0 && len(b.conditions) > b.pendingBase {
		rules := strings.Join(b.conditions[b.pendingBase:], " AND ")
		return from + " CROSS JOIN LATERAL (SELECT 1 WHERE " + rules + " OFFSET 0) pending_match WHERE " + strings.Join(b.conditions[:b.pendingBase], " AND ")
	}
	return from + " WHERE " + strings.Join(b.conditions, " AND ")
}

func collectionCount(user string, q domain.CollectionSearch) (string, []any, error) {
	b := collectionBase(user, q)
	// 先排除普通相簿，OFFSET 0 阻止优化器把昂贵规则提前到反连接前。翻页仍可按时间索引提前停止。
	sql := "SELECT count(*) FROM (SELECT asset.* FROM asset WHERE " + strings.Join(b.conditions, " AND ") + " OFFSET 0) asset"
	b.pendingBase = len(b.conditions)
	b.conditions = nil
	if err := addCollectionRules(&b, q); err != nil {
		return "", nil, err
	}
	if len(b.conditions) > 0 {
		sql = collectionFrom(sql+` LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`, &b, false)
	}
	return sql, b.args, nil
}

func collectionOrder(b *searchSQL, q domain.CollectionSearch) string {
	// 同一轮翻页使用相同种子，哈希相同时按唯一 ID 排序。
	if q.Oldest {
		return `asset."fileCreatedAt" ASC,asset.id ASC`
	}
	if q.ShuffleSeed != nil {
		return "hashtextextended(asset.id::text," + b.bind(int64(*q.ShuffleSeed)) + "::bigint),asset.id"
	}
	return `asset."fileCreatedAt" DESC,asset.id DESC`
}

// 首页和详情共用同一范围，按入库时间而非拍摄时间排序。只在详情读取整批照片。
const latestPhotoIDs = `SELECT id::text FROM asset WHERE "ownerId"=$1 AND visibility='timeline'
 AND type='IMAGE' AND "deletedAt" IS NULL ORDER BY "createdAt" DESC,id DESC LIMIT 200`

// 只读当前用户有权浏览的主题成员。优先避免低星及大幅裁切，再比较评级、分辨率和稳定的 ID。
// 只返回封面候选 ID，不加载整批照片详情。每个快照单独限制数量并核验成员身份。
const themeCoverIDsSQL = `SELECT a.id::text, ARRAY(
 SELECT p.id::text FROM album_asset m JOIN asset p ON p.id=m."assetId"
 WHERE m."albumId"=a.id AND p.type='IMAGE' AND p.visibility='timeline' AND p."deletedAt" IS NULL
 ORDER BY p.id LIMIT 200)
 FROM album a JOIN album_user u ON u."albumId"=a.id
 WHERE a."deletedAt" IS NULL AND u."userId"=$1 AND a.id=ANY($2::uuid[])`

const themeCoverSQL = `SELECT DISTINCT ON (t.album) t.album::text,p.id::text
FROM unnest($2::uuid[], $3::float8[]) t(album,ratio)
JOIN album a ON a.id=t.album AND a."deletedAt" IS NULL
JOIN album_user u ON u."albumId"=a.id AND u."userId"=$1
JOIN album_asset m ON m."albumId"=a.id
JOIN asset p ON p.id=m."assetId"
LEFT JOIN asset_exif x ON x."assetId"=p.id
WHERE p.type='IMAGE' AND p.visibility='timeline' AND p."deletedAt" IS NULL AND p.width>0 AND p.height>0
ORDER BY t.album,coalesce(x.rating,3)<3,
 abs(ln(p.width::float8/p.height/t.ratio))-0.08*coalesce(x.rating,2),
 p.width::bigint*p.height DESC,p.id`

func (s *MediaStore) SearchCollection(ctx context.Context, user string, q domain.CollectionSearch) (domain.SearchPage, int64, error) {
	if q.Explore != nil {
		return s.searchExplore(ctx, user, q.Explore)
	}
	if q.Mode == "suggestions" {
		page, err := s.pendingSuggestions(ctx, user, q)
		return page, 0, err
	}
	if q.Mode == "coverIds" && len(q.AlbumIDs) > 0 {
		rows, err := s.pool.Query(ctx, themeCoverIDsSQL, user, q.AlbumIDs)
		if err != nil {
			return domain.SearchPage{}, 0, err
		}
		defer rows.Close()
		covers := make(map[string][]string)
		for rows.Next() {
			var album string
			var ids []string
			if err := rows.Scan(&album, &ids); err != nil {
				return domain.SearchPage{}, 0, err
			}
			covers[album] = ids
		}
		return domain.SearchPage{CoverIDs: covers}, 0, rows.Err()
	}
	if q.Mode == "themeCovers" {
		rows, err := s.pool.Query(ctx, themeCoverSQL, user, q.AlbumIDs, q.CoverRatios)
		if err != nil {
			return domain.SearchPage{}, 0, err
		}
		defer rows.Close()
		covers := make(map[string]string)
		for rows.Next() {
			var album, id string
			if err := rows.Scan(&album, &id); err != nil {
				return domain.SearchPage{}, 0, err
			}
			covers[album] = id
		}
		return domain.SearchPage{ThemeCovers: covers}, 0, rows.Err()
	}
	if q.Mode == "coverIds" || q.Mode == "latestPhotos" || q.Mode == "latestCover" || q.Mode == "latestCovers" {
		sql, args := latestPhotoIDs, []any{user}
		if q.Exclusions != nil {
			b := searchSQL{args: args, conditions: []string{`asset."ownerId"=$1 AND asset.visibility='timeline' AND asset.type='IMAGE' AND asset."deletedAt" IS NULL`}}
			if err := b.excludeAlbums(user, q.Exclusions); err != nil {
				return domain.SearchPage{}, 0, err
			}
			sql = `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + ` ORDER BY asset."createdAt" DESC,asset.id DESC LIMIT 200`
			args = b.args
		}
		rows, err := s.pool.Query(ctx, sql, args...)
		if err != nil {
			return domain.SearchPage{}, 0, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err == nil && q.Mode == "coverIds" {
			return domain.SearchPage{CoverIDs: map[string][]string{"latest": ids}}, int64(len(ids)), nil
		}
		if err != nil || len(ids) == 0 {
			return domain.SearchPage{}, 0, err
		}
		total := int64(len(ids))
		if q.Mode == "latestCover" {
			ids = ids[:1]
		} else if q.Mode == "latestCovers" {
			ids = ids[:min(4, len(ids))]
		}
		items, err := s.unifiedDetails(ctx, ids, ids, domain.SmartSearchRequest{Legacy: domain.MetadataSearch{WithEXIF: q.Mode == "latestPhotos"}})
		return domain.SearchPage{Items: items}, total, err
	}
	ids, total, e := s.collectionIDs(ctx, user, q)
	if e != nil || q.Mode == "count" {
		return domain.SearchPage{}, total, e
	}
	const size = collectionPageSize
	page := domain.SearchPage{HasNext: len(ids) > size}
	if page.HasNext {
		ids = ids[:size]
	}
	if len(ids) > 0 {
		page.Items, e = s.unifiedDetails(ctx, ids, ids, domain.SmartSearchRequest{Legacy: domain.MetadataSearch{WithEXIF: true}})
	}
	return page, total, e
}

// 只合并前端生成的递归目录前缀和同目录下的文件名前缀。
// 其它运算符、非递归目录、混合 OR 和 NULL 比较仍走完整规则。
type prefixScope struct{ media, make, directory string }

func collectionPrefixes(rule domain.StructuredSearch) (prefixScope, []string, bool) {
	var key prefixScope
	var directory string
	for _, c := range rule.Filter.Conditions {
		if c.Value.Null || c.Value.Kind != domain.SearchText || c.Value.Text == "" {
			return key, nil, false
		}
		switch {
		case c.Field == "originalPath" && c.Operator == "startsWith" && directory == "":
			directory = c.Value.Text
		case c.Field == "visibility" && c.Operator == "eq" && c.Value.Text == "timeline":
		case c.Field == "type" && c.Operator == "eq" && key.media == "":
			key.media = c.Value.Text
		case c.Field == "make" && c.Operator == "eq" && key.make == "":
			key.make = c.Value.Text
		default:
			return key, nil, false
		}
	}
	if directory == "" {
		return key, nil, false
	}
	if len(rule.Or) == 0 {
		return key, []string{directory}, true
	}
	key.directory = directory
	var names []string
	for _, branch := range rule.Or {
		if len(branch.Conditions) != 1 {
			return key, nil, false
		}
		c := branch.Conditions[0]
		if c.Field != "originalFileName" || c.Operator != "startsWith" || c.Value.Null || c.Value.Kind != domain.SearchText {
			return key, nil, false
		}
		names = append(names, c.Value.Text)
	}
	return key, names, true
}

// 仅收窄现有可见范围。每次查询重新验证相簿访问权及成员，删除或取消共享后立即失效。
func (b *searchSQL) excludeAlbums(viewer string, q *domain.CollectionSearch) error {
	if q == nil {
		return nil
	}
	if len(q.AlbumIDs) > 0 {
		// 先求有权排除的成员 ID，避免低估行数后对每张候选反复扫描整个相册成员集合。
		b.conditions = append(b.conditions, `asset.id NOT IN(SELECT m."assetId" FROM album_asset m JOIN album a ON a.id=m."albumId" AND a."deletedAt" IS NULL JOIN album_user u ON u."albumId"=a.id WHERE m."assetId" IS NOT NULL AND u."userId"=`+b.bind(viewer)+`::uuid AND a.id=ANY(`+b.bind(q.AlbumIDs)+`::uuid[]))`)
	}
	if len(q.ExcludedIDs) > 0 {
		b.conditions = append(b.conditions, "asset.id<>ALL("+b.bind(q.ExcludedIDs)+"::uuid[])")
	}
	return addCollectionRules(b, *q)
}

const collectionPageSize = 100

func collectionPageSQL(user string, q domain.CollectionSearch) (string, []any, error) {
	b, e := collectionConditions(user, q)
	if e != nil {
		return "", nil, e
	}
	count := "0::bigint"
	if q.Page == 1 && q.Mode == "" {
		count = "count(*) OVER()"
	}
	sql := collectionFrom(`SELECT asset.id::text,`+count+` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`, &b, true) + ` ORDER BY ` + collectionOrder(&b, q) + ` LIMIT 101 OFFSET ` + b.bind((q.Page-1)*collectionPageSize)
	return sql, b.args, nil
}

func (s *MediaStore) collectionIDs(ctx context.Context, user string, q domain.CollectionSearch) ([]string, int64, error) {
	count := q.Mode == "count"
	build := collectionPageSQL
	if count {
		build = collectionCount
	}
	query, args, err := build(user, q)
	if err != nil {
		return nil, 0, err
	}
	var ids []string
	var total int64
	read := func(db sqlcgen.DBTX) error {
		if count {
			return db.QueryRow(ctx, query, args...).Scan(&total)
		}
		rows, err := db.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id, &total); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	}
	if q.AlbumIDs != nil || len(q.Structured)+len(q.Legacy) == 0 {
		err = read(s.pool)
	} else {
		// JIT 编译复杂排除规则的耗时可能远超扫描本身。只对本次待整理查询关闭，不影响连接池后续请求。
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL jit=off"); err != nil {
				return err
			}
			return read(tx)
		})
	}
	return ids, total, err
}
