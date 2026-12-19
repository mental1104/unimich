package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

// SearchStructured 在 ctx 下执行 query 的筛选树与 userID 的资源范围，使用固定 SQL 片段及绑定值。
// 新形状不补旧版 deletedAt 默认值；相簿限制在分支中生效，不能把一条共享关系扩展为全局查询许可。
func (s *MediaStore) SearchStructured(ctx context.Context, userID string, query domain.StructuredSearch) (domain.SearchPage, error) {
	b, e := s.portraitConditions(ctx, userID, query)
	if e != nil {
		return domain.SearchPage{}, e
	}
	column, nullable := structuredOrderColumn(query.OrderField)
	if column == "" {
		return domain.SearchPage{}, errors.New("unknown structured order")
	}
	direction := " DESC"
	if query.Ascending {
		direction = " ASC"
	}
	nullOrder := ""
	if nullable {
		nullOrder = " NULLS LAST"
	}
	order := column + direction + nullOrder + ",asset.id" + direction
	if query.Seed != "" && query.Browse.Order == "" {
		order = `md5(asset.id::text || ` + b.bind(query.Seed) + `),asset.id ASC`
	}
	if query.Browse.Order != "" {
		order = collectionOrder(&b, domain.CollectionSearch{Oldest: query.Browse.Order == "oldest", ShuffleSeed: query.Browse.ShuffleSeed})
	}
	statement := `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + " ORDER BY " + order + " LIMIT " + b.bind(query.Size+1) + " OFFSET " + b.bind(query.Offset)
	rows, e := s.pool.Query(ctx, statement, b.args...)
	if e != nil {
		return domain.SearchPage{}, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return domain.SearchPage{}, e
	}
	result := domain.SearchPage{HasNext: int64(len(ids)) > query.Size, Offset: query.Offset}
	if result.HasNext {
		ids = ids[:query.Size]
	}
	result.Items, e = s.searchItems(ctx, userID, ids, searchResultOptions{EXIF: query.WithEXIF, People: query.WithPeople, Stack: query.Browse.Enabled() || b.versionFilter})
	return result, e
}

// structuredSearchConditions 为 userID/query 构造原筛选树和相册分支范围，不附加排序和分页。
func structuredSearchConditions(userID string, query domain.StructuredSearch) (searchSQL, error) {
	b := searchSQL{}
	viewer := b.bind(userID) + "::uuid"
	b.filterAlbumBrowse(viewer, query.Browse)
	owner := `(asset."ownerId"=` + viewer + ` OR asset."ownerId" IN (SELECT p."sharedById" FROM partner p JOIN "user" shared ON shared.id=p."sharedById" JOIN "user" recipient ON recipient.id=p."sharedWithId" WHERE p."sharedWithId"=` + viewer + ` AND p."inTimeline" AND shared."deletedAt" IS NULL AND recipient."deletedAt" IS NULL))`
	b.conditions = append(b.conditions, `(asset.visibility!='locked' OR asset."ownerId"=`+viewer+`)`)
	topConfined := albumConfined(query.Filter)
	anyConfined := false
	for _, branch := range query.Or {
		anyConfined = anyConfined || albumConfined(branch)
	}
	if !topConfined && !anyConfined {
		b.conditions = append(b.conditions, owner)
	}
	expand := query.Browse.Enabled() && !topConfined && !anyConfined && (query.WithStacked == nil || *query.WithStacked)
	// 指定封面只验证该 ID 是否在展开后的相簿内，不能限制用于命中的版本。
	var candidates domain.SearchBranch
	if expand {
		var saved domain.SearchBranch
		for _, c := range query.Filter.Conditions {
			if c.Field == "id" {
				candidates.Conditions = append(candidates.Conditions, c)
			} else {
				saved.Conditions = append(saved.Conditions, c)
			}
		}
		query.Filter = saved
	}
	base := len(b.conditions)
	top, indexed, e := b.albumFilter(query.Filter, expand && query.Browse.Order != "" && len(query.Or) == 0)
	if e != nil {
		return searchSQL{}, e
	}
	b.conditions = append(b.conditions, top)
	branches := []string{}
	for _, branch := range query.Or {
		expression, e := b.structuredBranch(branch)
		if e != nil {
			return searchSQL{}, e
		}
		if !topConfined && anyConfined && !albumConfined(branch) {
			expression = "(" + expression + " AND " + owner + ")"
		}
		branches = append(branches, expression)
	}
	if len(branches) > 0 {
		b.conditions = append(b.conditions, "("+strings.Join(branches, " OR ")+")")
	}
	if query.WithStacked != nil && !*query.WithStacked {
		b.conditions = append(b.conditions, `asset."stackId" IS NULL`)
	}
	if expand {
		if err := b.structuredVersions(base, query, indexed); err != nil {
			return searchSQL{}, err
		}
	}
	if len(candidates.Conditions) > 0 {
		expr, err := b.structuredBranch(candidates)
		if err != nil {
			return searchSQL{}, err
		}
		b.conditions = append(b.conditions, expr)
	}
	return b, nil
}

// albumConfined 判断 branch 是否含 any/all 相簿正向限制；none 只排除，不扩展搜索资源范围。
func albumConfined(branch domain.SearchBranch) bool {
	for _, condition := range branch.Conditions {
		if condition.Field == "albumIds" && (condition.Operator == "any" || condition.Operator == "all") {
			return true
		}
	}
	return false
}

// structuredOrderColumn 为 field 返回允许的列和 NULLS LAST 要求，未知输入不能变为 SQL 标识符。
func structuredOrderColumn(field string) (string, bool) {
	switch field {
	case "fileCreatedAt":
		return `asset."fileCreatedAt"`, false
	case "localDateTime":
		return `asset."localDateTime"`, false
	case "fileSizeInBytes":
		return `asset_exif."fileSizeInByte"`, true
	case "rating":
		return `asset_exif.rating`, true
	}
	return "", false
}

// structuredBranch 将 branch 中条件按 AND 组合；空根筛选等价于 true，OR 的空分支已在边界拒绝。
func (b *searchSQL) structuredBranch(branch domain.SearchBranch) (string, error) {
	conditions := []string{}
	var times []string
	encoded := []domain.SearchCondition{}
	for _, condition := range branch.Conditions {
		if condition.Field == "encodedVideoPath" {
			encoded = append(encoded, condition)
			continue
		}
		expression, e := b.structuredCondition(condition)
		if e != nil {
			return "", e
		}
		if b.pendingBase > 0 && condition.Field == "takenAt" && expression != "" {
			times = append(times, "("+expression+")")
			continue
		}
		if expression != "" {
			conditions = append(conditions, "("+expression+")")
		}
	}
	if len(encoded) > 0 {
		parts := []string{}
		for _, condition := range encoded {
			expression, e := b.compareSearch(`f.path`, condition.Operator, condition.Value)
			if e != nil {
				return "", e
			}
			parts = append(parts, expression)
		}
		conditions = append(conditions, `EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='encoded_video' AND NOT f."isEdited" AND `+strings.Join(parts, " AND ")+`)`)
	}
	if len(times) > 0 {
		// 待整理只关心是否命中。先判断拍摄时间，避免在时段外计算球面距离或匹配路径。
		when := strings.Join(times, " AND ")
		if len(conditions) == 0 {
			return "(" + when + ")", nil
		}
		return "(CASE WHEN " + when + " THEN " + strings.Join(conditions, " AND ") + " ELSE false END)", nil
	}
	if len(conditions) == 0 {
		return "true", nil
	}
	return "(" + strings.Join(conditions, " AND ") + ")", nil
}

// structuredCondition 为 condition 选择白名单列或 EXISTS 谓词；只接受已声明的字段，不拼接外部表达式。
func (b *searchSQL) structuredCondition(condition domain.SearchCondition) (string, error) {
	field := string(condition.Field)
	value := condition.Value
	// 这些字段具有特殊 NULL、关联或分类语义，不能当作普通同名列处理。
	switch field {
	case "forkGroups":
		if condition.Operator != "any" || value.Kind != domain.SearchGroups || len(value.Groups) == 0 {
			return "", errors.New("invalid search groups")
		}
		parts := make([]string, 0, len(value.Groups))
		for _, group := range value.Groups {
			if len(group.Conditions) == 0 {
				return "", errors.New("empty search group")
			}
			expression, err := b.structuredBranch(group)
			if err != nil {
				return "", err
			}
			parts = append(parts, expression)
		}
		return "(" + strings.Join(parts, " OR ") + ")", nil
	case "personIds", "tagIds", "albumIds":
		return b.structuredIDs(condition)
	case "forkGeo":
		if condition.Operator != "within" || len(value.Numbers) != 3 {
			return "", errors.New("invalid GPS circle")
		}
		lat, lon, radius := b.bind(value.Numbers[0]), b.bind(value.Numbers[1]), b.bind(value.Numbers[2])
		// 半正矢公式跨越日期变更线仍有效。先检查两个坐标，避免缺失定位时误命中。
		return `asset_exif.latitude BETWEEN -90 AND 90 AND asset_exif.longitude BETWEEN -180 AND 180
            AND 12742017.6 * asin(sqrt(least(1.0,
            power(sin(radians(asset_exif.latitude - ` + lat + `::float8)/2),2)
            + cos(radians(` + lat + `::float8))*cos(radians(asset_exif.latitude))
            * power(sin(radians(asset_exif.longitude - ` + lon + `::float8)/2),2)))) <= ` + radius + `::float8`, nil
	case "forkPixelSize":
		var matches []string
		for _, size := range value.Texts {
			if size == "tall-portrait" {
				matches = append(matches, tallPortrait)
				continue
			}
			pair, rotate := strings.CutSuffix(size, ":rotate")
			width, height, ok := strings.Cut(pair, "x")
			if !ok {
				return "", errors.New("invalid pixel size")
			}
			w, h := b.bind(width)+"::text::int", b.bind(height)+"::text::int"
			matches = append(matches, "(asset.width="+w+" AND asset.height="+h+")")
			if rotate && width != height {
				matches = append(matches, "(asset.width="+h+" AND asset.height="+w+")")
			}
		}
		if len(matches) == 0 {
			return "", errors.New("empty pixel sizes")
		}
		return "coalesce((" + strings.Join(matches, " OR ") + "),false)", nil
	case "isMotion":
		if value.Flag {
			return `asset."livePhotoVideoId" IS NOT NULL`, nil
		}
		return `asset."livePhotoVideoId" IS NULL`, nil
	case "hasAlbums", "hasTags", "hasPeople", "isEncoded":
		predicate := ""
		switch field {
		case "hasAlbums":
			predicate = `EXISTS(SELECT 1 FROM album_asset aa WHERE aa."assetId"=asset.id)`
		case "hasTags":
			predicate = `EXISTS(SELECT 1 FROM tag_asset t WHERE t."assetId"=asset.id)`
		case "hasPeople":
			predicate = `EXISTS(SELECT 1 FROM asset_face f WHERE f."assetId"=asset.id AND f."deletedAt" IS NULL AND f."isVisible")`
		case "isEncoded":
			predicate = `EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='encoded_video')`
		}
		if !value.Flag {
			predicate = "NOT " + predicate
		}
		return predicate, nil
	case "orientation":
		if value.Text == "landscape" {
			return `asset.width>asset.height`, nil
		}
		return `asset.width<asset.height`, nil
	case "forkVersionCount":
		b.versionFilter = true
		return photoVersionPredicate(b.bind(int64(value.Number)) + "::bigint"), nil
	case "isPanorama", "isPhoneVideo", "isScreenshot", "isNintendo3dsScreenshot", "isSwitchScreenshot", "isSteamScreenshot", "isDeltaScreenshot", "forkIphoneScreenshot", "forkIpadScreenshot", "forkLightroomResult", "forkAffinityResult", "forkPhotoVersionsOverThree", "resolution":
		if field == "forkPhotoVersionsOverThree" {
			b.versionFilter = true
		}
		predicate, ok := mediaSearchPredicate(field, value.Text)
		if !ok {
			return "", errors.New("unknown media predicate")
		}
		if field != "resolution" && !value.Flag {
			predicate = "NOT (" + predicate + ")"
		}
		return predicate, nil
	case "ocr":
		return `EXISTS(SELECT 1 FROM ocr_search o WHERE o."assetId"=asset.id AND f_unaccent(o.text) %>> f_unaccent(` + b.bind(searchTokens(value.Text)) + `::text))`, nil
	case "exposureTime":
		return b.exposureCondition(condition)
	}
	column := ""
	switch field {
	case "id", "libraryId", "type", "visibility", "isFavorite", "isOffline", "originalFileName", "originalPath":
		column = `asset."` + field + `"`
	case "city", "state", "country", "make", "model", "lensModel", "description", "rating", "iso", "fNumber", "focalLength":
		column = `asset_exif."` + field + `"`
	case "fileSizeInBytes":
		column = `asset_exif."fileSizeInByte"`
	case "takenAt":
		column = `asset."fileCreatedAt"`
	case "createdAt", "updatedAt":
		column = `asset."` + field + `"`
	case "trashedAt":
		column = `asset."deletedAt"`
	case "checksum":
		column = `asset.checksum`
	default:
		return "", errors.New("unknown structured search field")
	}
	return b.compareSearch(column, condition.Operator, value)
}

// compareSearch 对固定 column 应用 operator 与 value；列来自上方白名单，操作符必须经固定分派。
func (b *searchSQL) compareSearch(column string, operator domain.SearchOperator, value domain.SearchValue) (string, error) {
	if value.Null {
		switch operator {
		case "eq":
			return column + " IS NULL", nil
		case "ne":
			return column + " IS NOT NULL", nil
		}
		return "", errors.New("invalid null comparison")
	}
	if operator == "in" || operator == "notIn" {
		placeholders := []string{}
		switch value.Kind {
		case domain.SearchNumbers:
			for _, item := range value.Numbers {
				placeholders = append(placeholders, b.bind(item))
			}
		case domain.SearchHashes:
			for _, item := range value.Hashes {
				placeholders = append(placeholders, b.bind(item))
			}
		case domain.SearchTexts:
			for _, item := range value.Texts {
				placeholders = append(placeholders, b.bind(item))
			}
		default:
			return "", errors.New("invalid list comparison")
		}
		if len(placeholders) == 0 {
			return "", errors.New("empty comparison list")
		}
		op := " IN "
		if operator == "notIn" {
			op = " NOT IN "
		}
		return column + op + "(" + strings.Join(placeholders, ",") + ")", nil
	}
	if operator == "like" || operator == "notLike" || operator == "startsWith" || operator == "endsWith" {
		operand := `f_unaccent(` + b.bind(value.Text) + `::text)`
		switch operator {
		case "like", "notLike":
			operand = `'%' || ` + operand + ` || '%'`
		case "startsWith":
			operand += ` || '%'`
		case "endsWith":
			operand = `'%' || ` + operand
		}
		op := " ILIKE "
		if operator == "notLike" {
			op = " NOT ILIKE "
		}
		if b.pendingBase > 0 && (column == `asset."originalPath"` || column == `asset."originalFileName"`) {
			return b.pendingText(column) + strings.Replace(op, "ILIKE", "LIKE", 1) + "lower(" + operand + ")", nil
		}
		return "f_unaccent(" + column + ")" + op + "(" + operand + ")", nil
	}
	op := ""
	switch operator {
	case "eq":
		op = "="
	case "ne":
		op = "!="
	case "lt":
		op = "<"
	case "lte":
		op = "<="
	case "gt":
		op = ">"
	case "gte":
		op = ">="
	default:
		return "", errors.New("unknown comparison operator")
	}
	var operand any
	switch value.Kind {
	case domain.SearchText:
		operand = value.Text
	case domain.SearchNumber:
		operand = value.Number
	case domain.SearchBoolean:
		operand = value.Flag
	case domain.SearchDate:
		operand = value.Date
	case domain.SearchHash:
		operand = value.Hash
	default:
		return "", errors.New("invalid scalar comparison")
	}
	return column + op + b.bind(operand), nil
}

// structuredIDs 将 condition 的 any/all/none 转为相关子查询，all 去重后再按 COUNT DISTINCT 约束。
func (b *searchSQL) structuredIDs(condition domain.SearchCondition) (string, error) {
	ids := condition.Value.Texts
	if condition.Operator == "all" {
		unique := []string{}
		seen := map[string]bool{}
		for _, id := range ids {
			if !seen[id] {
				unique = append(unique, id)
				seen[id] = true
			}
		}
		ids = unique
	}
	var from, column, extra string
	switch condition.Field {
	case "albumIds":
		from = `album_asset r`
		column = `r."albumId"`
	case "personIds":
		from = `asset_face r`
		column = `r."personGroupId"`
		extra = ` AND r."deletedAt" IS NULL AND r."isVisible"`
	case "tagIds":
		from = `tag_asset r JOIN tag_closure c ON c.id_descendant=r."tagId"`
		column = `c.id_ancestor`
	default:
		return "", errors.New("unknown relationship filter")
	}
	query := `SELECT 1 FROM ` + from + ` WHERE r."assetId"=asset.id` + extra + ` AND ` + column + `=ANY(` + b.bind(ids) + `::uuid[])`
	switch condition.Operator {
	case "all":
		if len(ids) > 1 {
			query += ` GROUP BY r."assetId" HAVING count(DISTINCT ` + column + `)=` + b.bind(int64(len(ids)))
		}
	case "any", "none":
	default:
		return "", errors.New("unknown relationship operator")
	}
	result := "EXISTS(" + query + ")"
	if condition.Operator == "none" {
		result = "NOT " + result
	}
	return result, nil
}

// exposureCondition 将 condition 与原 EXIF 分数/小数解析表达式组合；原实现不使用 in/notIn，保留该行为。
func (b *searchSQL) exposureCondition(condition domain.SearchCondition) (string, error) {
	if condition.Operator == "in" || condition.Operator == "notIn" {
		return "", nil
	}
	seconds := `(CASE WHEN asset_exif."exposureTime" ~ '^[0-9]+([.][0-9]+)?/[0-9]+([.][0-9]+)?$' THEN split_part(asset_exif."exposureTime",'/',1)::numeric/nullif(split_part(asset_exif."exposureTime",'/',2)::numeric,0) WHEN asset_exif."exposureTime" ~ '^[0-9]+([.][0-9]+)?$' THEN asset_exif."exposureTime"::numeric ELSE NULL END)`
	if condition.Operator == "eq" || condition.Operator == "ne" {
		op := "<"
		if condition.Operator == "ne" {
			op = ">="
		}
		return `abs(` + seconds + `-` + b.bind(condition.Value.Number) + `::numeric)` + op + `0.000000001`, nil
	}
	return b.compareSearch(seconds, condition.Operator, condition.Value)
}
