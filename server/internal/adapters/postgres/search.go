package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
)

// searchSQL 将动态条件限制在适配器，只有固定 SQL 片段可进入表达式，用户值始终绑定为参数。
type searchSQL struct {
	versionFilter    bool
	pendingBase      int // 待整理基础条件的数量，其他查询为零。
	needsPendingText bool
	args             []any
	conditions       []string
}

// bind 为 value 分配位置参数并返回占位符；SQL 类型由固定谓词中的上下文确定。
func (b *searchSQL) bind(value any) string {
	b.args = append(b.args, value)
	return fmt.Sprintf("$%d", len(b.args))
}

// SearchAlbumText 在 ctx 下按 userID 可读目录匹配 text，通配符按原实现转义，个人大组不跨用户。
func (s *MediaStore) SearchAlbumText(ctx context.Context, userID, text string) ([]string, error) {
	pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text) + "%"
	rows, e := s.pool.Query(ctx, `SELECT album.id::text FROM album WHERE album."deletedAt" IS NULL
 AND EXISTS(SELECT 1 FROM album_user au WHERE au."albumId"=album.id AND au."userId"=$1)
 AND (album."albumName" ILIKE $2 OR album.description ILIKE $2 OR album."customGroupName" ILIKE $2
 OR EXISTS(SELECT 1 FROM album_tag at JOIN tag ON tag.id=at."tagId" WHERE at."albumId"=album.id AND tag.value ILIKE $2)
 OR EXISTS(SELECT 1 FROM fork_album_group_category m JOIN fork_album_category c ON c.id=m."categoryId" WHERE m."userId"=$1 AND c."userId"=$1 AND m."groupName"=trim(coalesce(album."customGroupName",'')) AND c.name ILIKE $2)
 OR ('默认' ILIKE $2 AND NOT EXISTS(SELECT 1 FROM fork_album_group_category m JOIN fork_album_category c ON c.id=m."categoryId" WHERE m."userId"=$1 AND c."userId"=$1 AND m."groupName"=trim(coalesce(album."customGroupName",'')))))
 ORDER BY album."createdAt" DESC`, userID, pattern)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SearchMetadata 在 ctx 下按 userID/elevated/query 构造参数化旧版查询，再加载每页实际响应关系。
// 暂未批量装配关联，查询次数随页大小增加；性能基准前不能宣称查询性能已对齐。
func (s *MediaStore) SearchMetadata(ctx context.Context, userID string, elevated bool, query domain.MetadataSearch) (domain.SearchPage, error) {
	b, e := legacySearchConditions(userID, elevated, query, false)
	if e != nil {
		return domain.SearchPage{}, e
	}
	direction := " DESC"
	if query.Ascending {
		direction = " ASC"
	}
	order := `asset."fileCreatedAt"` + direction + `,asset.id` + direction
	if query.Seed != "" && query.Browse.Order == "" {
		order = `md5(asset.id::text || ` + b.bind(query.Seed) + `),asset.id ASC`
	}
	if query.Browse.Order != "" {
		order = collectionOrder(&b, domain.CollectionSearch{Oldest: query.Browse.Order == "oldest", ShuffleSeed: query.Browse.ShuffleSeed})
	}
	statement := `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ") + " ORDER BY " + order + " LIMIT " + b.bind(query.Size+1) + " OFFSET " + b.bind((query.Page-1)*query.Size)
	rows, e := s.pool.Query(ctx, statement, b.args...)
	if e != nil {
		return domain.SearchPage{}, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return domain.SearchPage{}, e
	}
	result := domain.SearchPage{Items: []domain.AssetDetail{}, HasNext: int64(len(ids)) > query.Size}
	if result.HasNext {
		ids = ids[:query.Size]
	}
	result.Items, e = s.searchItems(ctx, userID, ids, searchResultOptions{EXIF: query.WithEXIF, People: query.WithPeople, Stack: true})
	return result, e
}

// legacySearchConditions 为 userID/elevated 和 query 生成参数化筛选；不加分页、排序或结果关联。
// constrainOwners 对齐原统计始终传入 userIds 的行为；列表在已授权相册范围内则允许其他所有者。
func legacySearchConditions(userID string, elevated bool, query domain.MetadataSearch, constrainOwners bool) (searchSQL, error) {
	b := searchSQL{}
	viewer := b.bind(userID) + "::uuid"
	b.filterAlbumBrowse(viewer, query.Browse)
	b.conditions = append(b.conditions, `(asset.visibility!='locked' OR asset."ownerId"=`+viewer+`)`)
	if query.Visibility != "" {
		b.conditions = append(b.conditions, "asset.visibility="+b.bind(query.Visibility))
	} else if !elevated {
		b.conditions = append(b.conditions, "asset.visibility!='locked'")
	}
	if constrainOwners || (len(query.AlbumIDs) == 0 && len(query.AlbumIDsAny) == 0) {
		// 只有 inTimeline 的有效分享方进入默认搜索；锁定范围始终仅本人。
		owner := `asset."ownerId"=` + viewer
		if query.Visibility != "locked" {
			owner += ` OR asset."ownerId" IN (SELECT p."sharedById" FROM partner p JOIN "user" shared ON shared.id=p."sharedById" JOIN "user" recipient ON recipient.id=p."sharedWithId" WHERE p."sharedWithId"=` + viewer + ` AND p."inTimeline" AND shared."deletedAt" IS NULL AND recipient."deletedAt" IS NULL)`
		}
		b.conditions = append(b.conditions, "("+owner+")")
	}
	if len(query.AlbumIDs) > 0 {
		b.conditions = append(b.conditions, `(SELECT count(DISTINCT aa."albumId") FROM album_asset aa WHERE aa."assetId"=asset.id AND aa."albumId"=ANY(`+b.bind(query.AlbumIDs)+`::uuid[]))=`+b.bind(int64(len(query.AlbumIDs))))
	}
	if len(query.AlbumIDsAny) > 0 {
		b.conditions = append(b.conditions, `EXISTS(SELECT 1 FROM album_asset aa WHERE aa."assetId"=asset.id AND aa."albumId"=ANY(`+b.bind(query.AlbumIDsAny)+`::uuid[]))`)
	}
	if !query.WithDeleted {
		b.conditions = append(b.conditions, `asset."deletedAt" IS NULL`)
	}
	base := len(b.conditions)
	expand := query.Browse.Enabled() && len(query.AlbumIDs) == 0 && len(query.AlbumIDsAny) == 0 && (query.WithStacked == nil || *query.WithStacked)
	if query.WithEXIF {
		b.conditions = append(b.conditions, `asset_exif."assetId" IS NOT NULL`)
	}
	if query.WithStacked != nil && !*query.WithStacked {
		b.conditions = append(b.conditions, `asset."stackId" IS NULL`)
	}
	var candidates []string
	for _, term := range query.Terms {
		if formatFilter(term.Field, "like", term.Text) {
			expand = false
		}
		condition, e := b.legacyTerm(term, len(query.AlbumIDs) > 0)
		if e != nil {
			return searchSQL{}, e
		}
		if condition != "" {
			if expand && term.Field == "id" {
				candidates = append(candidates, condition)
				continue
			}
			b.conditions = append(b.conditions, condition)
		}
	}
	if expand {
		b.includeVersions(base, "")
	}
	b.conditions = append(b.conditions, candidates...)
	return b, nil
}

// searchResultOptions 限定每种查询实际加载的关联；结构化查询在版本筛选或智能相簿浏览时加载 stack。
type searchResultOptions struct{ EXIF, People, Stack bool }

// searchItems 在 ctx 下装配 ids 的真实公开字段，userID 限定人物命名，options 只控制原查询会加载的关联。
// 多次查询的一致性和批量加载仍需后续验收，不能把本方法当性能优化。
func (s *MediaStore) searchItems(ctx context.Context, userID string, ids []string, options searchResultOptions) ([]domain.AssetDetail, error) {
	items := make([]domain.AssetDetail, 0, len(ids))
	for _, id := range ids {
		// 先用 sqlc 固定查询加载实体；不走详情接口的更宽关联和任务账本。
		row, e := s.q.AssetDetail(ctx, id)
		if e != nil {
			return nil, e
		}
		item := assetReadModel(row)
		if options.EXIF {
			exif, e := s.q.AssetEXIF(ctx, id)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return nil, e
			}
			if e == nil {
				item.EXIF = assetEXIFModel(exif)
			}
		}
		if options.People {
			people, e := s.q.AssetPeople(ctx, sqlcgen.AssetPeopleParams{AssetId: id, OwnerId: userID})
			if e != nil {
				return nil, e
			}
			seen := map[string]bool{}
			for _, p := range people {
				if seen[p.PersonGroupId] {
					continue
				}
				seen[p.PersonGroupId] = true
				person := domain.AssetPerson{ID: p.PersonGroupId, Name: p.Name, Thumbnail: p.ThumbnailPath, Hidden: p.IsHidden, Favorite: p.IsFavorite, Color: p.Color, UpdatedAt: p.UpdatedAt}
				if p.BirthDate.Valid {
					person.BirthDate = &p.BirthDate.Time
				}
				item.People = append(item.People, person)
			}
		}
		if options.Stack && row.StackId != nil {
			stack := domain.AssetStack{}
			e := s.pool.QueryRow(ctx, `SELECT s.id::text,s."primaryAssetId"::text,(SELECT count(*) FROM asset a WHERE a."stackId"=s.id AND a."deletedAt" IS NULL) FROM stack s WHERE s.id=$1`, *row.StackId).Scan(&stack.ID, &stack.PrimaryID, &stack.Count)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return nil, e
			}
			if e == nil {
				item.Stack = &stack
			}
		}
		items = append(items, item)
	}
	return items, nil
}

// legacyTerm 为验证后的 term 生成固定字段谓词，inAlbum 决定旧版 isNotInAlbum 的忽略规则。
func (b *searchSQL) legacyTerm(term domain.SearchTerm, inAlbum bool) (string, error) {
	field := string(term.Field)
	switch field {
	case "previewPath", "thumbnailPath":
		return "", nil // 原旧版 builder 接受但不使用这两个路径字段。
	case "id", "type", "libraryId":
		if term.Text == "" {
			return "", nil
		}
		return `asset."` + field + `"=` + b.bind(term.Text), nil
	case "checksum":
		if term.Text == "" {
			return "", nil
		}
		return `asset.checksum=` + b.bind(term.Bytes), nil
	case "isFavorite", "isOffline":
		return `asset."` + field + `"=` + b.bind(term.Flag), nil
	case "isMotion":
		if term.Flag {
			return `asset."livePhotoVideoId" IS NOT NULL`, nil
		}
		return `asset."livePhotoVideoId" IS NULL`, nil
	case "isEncoded":
		condition := `EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='encoded_video')`
		if !term.Flag {
			condition = "NOT " + condition
		}
		return condition, nil
	case "isNotInAlbum", "isInAlbum":
		if !term.Flag || (field == "isNotInAlbum" && inAlbum) {
			return "", nil
		}
		condition := `EXISTS(SELECT 1 FROM album_asset aa WHERE aa."assetId"=asset.id)`
		if field == "isNotInAlbum" {
			condition = "NOT " + condition
		}
		return condition, nil
	case "withStacked":
		return "", nil
	case "city", "state", "country", "make", "model", "lensModel", "rating":
		column := `asset_exif."` + field + `"`
		var condition string
		if term.Null {
			condition = column + " IS NULL"
		} else if field == "rating" {
			condition = column + "=" + b.bind(term.Number)
		} else {
			condition = column + "=" + b.bind(term.Text)
		}
		return `(asset_exif."assetId" IS NOT NULL AND ` + condition + `)`, nil
	case "deviceModels":
		return `asset_exif.model=ANY(` + b.bind(term.Values) + `::text[])`, nil
	case "description", "originalFileName", "originalPath":
		if term.Text == "" {
			return "", nil
		}
		column := `asset."` + field + `"`
		if field == "description" {
			column = `asset_exif.description`
		}
		return `f_unaccent(` + column + `) ILIKE '%' || f_unaccent(` + b.bind(term.Text) + `::text) || '%'`, nil
	case "encodedVideoPath":
		if term.Text == "" {
			return "", nil
		}
		return `EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='encoded_video' AND NOT f."isEdited" AND f.path=` + b.bind(term.Text) + `)`, nil
	case "ocr":
		if term.Text == "" {
			return "", nil
		}
		return `EXISTS(SELECT 1 FROM ocr_search o WHERE o."assetId"=asset.id AND f_unaccent(o.text) %>> f_unaccent(` + b.bind(searchTokens(term.Text)) + `::text))`, nil
	case "createdBefore", "createdAfter", "updatedBefore", "updatedAfter", "trashedBefore", "trashedAfter", "takenBefore", "takenAfter":
		column := map[string]string{"created": "createdAt", "updated": "updatedAt", "trashed": "deletedAt", "taken": "fileCreatedAt"}
		prefix := strings.TrimSuffix(strings.TrimSuffix(field, "Before"), "After")
		op := ">="
		if strings.HasSuffix(field, "Before") {
			op = "<="
		}
		return `asset."` + column[prefix] + `"` + op + b.bind(term.Date), nil
	case "orientation":
		if term.Text == "landscape" {
			return `asset.width>asset.height`, nil
		}
		return `asset.width<asset.height`, nil
	case "tagIds", "personIds":
		if term.Null {
			return `NOT EXISTS(SELECT 1 FROM tag_asset t WHERE t."assetId"=asset.id)`, nil
		}
		if len(term.Values) == 0 {
			return "", nil
		}
		if field == "tagIds" {
			return `(SELECT count(DISTINCT c.id_ancestor) FROM tag_asset t JOIN tag_closure c ON c.id_descendant=t."tagId" WHERE t."assetId"=asset.id AND c.id_ancestor=ANY(` + b.bind(term.Values) + `::uuid[]))>=` + b.bind(int64(len(term.Values))), nil
		}
		return `(SELECT count(DISTINCT f."personGroupId") FROM asset_face f WHERE f."assetId"=asset.id AND f."deletedAt" IS NULL AND f."isVisible" AND f."personGroupId"=ANY(` + b.bind(term.Values) + `::uuid[]))=` + b.bind(int64(len(term.Values))), nil
	default:
		condition, ok := mediaSearchPredicate(field, term.Text)
		if !ok {
			return "", errors.New("unknown metadata search field")
		}
		if field != "resolution" && !term.Flag {
			condition = "NOT (" + condition + ")"
		}
		return "(" + condition + ")", nil
	}
}

// searchTokens 委托原OCR规则；text不因调用方处于搜索或恢复迁移而改变分词。
func searchTokens(text string) string { return domain.OCRSearchTokens(text) }

var _ ports.SearchStore = (*MediaStore)(nil)

// 先限定本人收藏和临时浏览范围，再做分页，避免混入伙伴自己的收藏。
func (b *searchSQL) filterAlbumBrowse(viewer string, browse domain.AlbumBrowse) {
	b.filterRatings(browse.Ratings)
	if browse.Media != "" {
		b.conditions = append(b.conditions, "asset.type="+b.bind(browse.Media))
	}
	if browse.Favorites {
		b.conditions = append(b.conditions, `asset."ownerId"=`+viewer+` AND asset."isFavorite"`)
	}
}
