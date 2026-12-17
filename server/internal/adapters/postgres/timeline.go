package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"strings"
)

// 保留没有 EXIF 行的未评级资产，月计数、明细和平铺分页统一在数据库筛选。
func (b *searchSQL) filterRatings(ratings []int32) {
	if len(ratings) > 0 {
		b.conditions = append(b.conditions, "COALESCE(asset_exif.rating,0)=ANY("+b.bind(ratings)+"::integer[])")
	}
}

// 仅人物关系依赖 asset_face，可直接与权限条件合并。混合规则仍保留原来的分层过滤。
func timelinePeopleOnly(q *domain.CollectionSearch) bool {
	if q == nil {
		return true
	}
	if len(q.Legacy) > 0 {
		return false
	}
	for _, rule := range q.Structured {
		if len(rule.Or) > 0 || len(rule.Filter.Conditions) != 1 || rule.Filter.Conditions[0].Field != "personIds" {
			return false
		}
	}
	return true
}

// 仅 Fork POST 月桶按版本组排序。共享相册可能只授权一张图，不能从它推断其他成员的时间。
func timelineAddedAt(q domain.TimelineQuery) string {
	if q.OrderBy == "createdAt" && q.Stacked && q.Exclusions != nil && q.AlbumID == "" && q.PersonID == "" && q.TagID == "" && q.Box == nil && !q.Random && !q.Trashed && (q.Visibility == "" || q.Visibility == "timeline") {
		return "asset.group_added_at"
	}
	return `asset."createdAt"`
}

// timelineSQL 构造 actor/q 的参数化固定谓词；detail 保留原桶内容的 EXIF、删除终态与堆叠差异。
func timelineSQL(actor domain.Actor, q domain.TimelineQuery, detail bool) (*searchSQL, string, string) {
	b := &searchSQL{}
	viewer := ""
	// 只有实际引用身份的条件才绑定参数，避免仅 ScopeUsers 查询留下无法推导类型的参数空洞。
	if (q.PersonID != "" && q.ScopeUsers != nil) || q.AlbumLike == "mine" || q.SharedAlbums {
		viewer = b.bind(actor.User.ID) + "::uuid"
	}
	shared := ""
	if q.SharedAlbums {
		shared = `asset."ownerId"<>` + viewer + ` AND EXISTS(SELECT 1 FROM album_asset timeline_aa JOIN album timeline_album ON timeline_album.id=timeline_aa."albumId" AND timeline_album."deletedAt" IS NULL JOIN album_user timeline_user ON timeline_user."albumId"=timeline_album.id AND timeline_user."userId"=` + viewer + ` WHERE timeline_aa."assetId"=asset.id)`
	}
	exifJoin := ` LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`
	from := ` FROM asset`
	// 外部库资源可能尚无EXIF行；明细与月计数保留同一资产集合，缺失可选元数据返回null。
	if q.Trashed {
		b.conditions = append(b.conditions, `asset."deletedAt" IS NOT NULL`, `asset.status!='deleted'`)
	} else {
		b.conditions = append(b.conditions, `asset."deletedAt" IS NULL`)
	}
	if q.Visibility == "" {
		b.conditions = append(b.conditions, `asset.visibility IN ('archive','timeline')`)
	} else {
		b.conditions = append(b.conditions, `asset.visibility=`+b.bind(q.Visibility))
	}
	if q.AssetType != "" {
		b.conditions = append(b.conditions, `asset.type=`+b.bind(q.AssetType))
	}
	// 首页全库计数先顺序筛出可用资产，避免按主键遍历两张大表。未评级包括无 EXIF、NULL 和零值。
	homeCount := !detail && q.SharedAlbums && q.ScopeUsers != nil && q.AlbumID == "" && q.PersonID == "" && q.TagID == "" && q.Box == nil && q.Favorite == nil
	unrated := len(q.Ratings) == 1 && q.Ratings[0] == 0
	if homeCount && (len(q.Ratings) == 0 || unrated) && timelinePeopleOnly(q.Exclusions) {
		from = ` FROM (SELECT id,"ownerId","stackId","localDateTime","createdAt" FROM asset WHERE ` + strings.Join(b.conditions, " AND ") + ` OFFSET 0) asset`
		exifJoin = ""
		b.conditions = nil
		if unrated {
			b.conditions = append(b.conditions, `NOT EXISTS(SELECT 1 FROM (SELECT "assetId" FROM asset_exif WHERE rating<>0 OFFSET 0) rated WHERE rated."assetId"=asset.id)`)
		}
	} else {
		b.filterRatings(q.Ratings)
	}
	if q.AlbumID != "" {
		b.filterRatings(q.AlbumRatings)
		b.conditions = append(b.conditions, `EXISTS(SELECT 1 FROM album_asset aa WHERE aa."assetId"=asset.id AND aa."albumId"=`+b.bind(q.AlbumID)+`::uuid)`)
	}
	if q.PersonID != "" {
		b.conditions = append(b.conditions, `EXISTS(SELECT 1 FROM asset_face f WHERE f."assetId"=asset.id AND f."personGroupId"=`+b.bind(q.PersonID)+`::uuid AND f."deletedAt" IS NULL AND f."isVisible" IS TRUE)`)
	}
	if q.ScopeUsers != nil {
		scope := `asset."ownerId"=ANY(` + b.bind(q.ScopeUsers) + `::uuid[])`
		if q.PersonID != "" {
			scope += ` OR EXISTS(SELECT 1 FROM album_asset aa JOIN album al ON al.id=aa."albumId" AND al."deletedAt" IS NULL JOIN album_user au ON au."albumId"=al.id AND au."userId"=` + viewer + ` WHERE aa."assetId"=asset.id)`
		}
		if shared != "" {
			scope += ` OR (` + shared + `)`
		}
		b.conditions = append(b.conditions, "("+scope+")")
	}
	if q.AlbumLike != "" {
		liked := `EXISTS(SELECT 1 FROM activity a JOIN "user" liker ON liker.id=a."userId" AND liker."deletedAt" IS NULL WHERE a."assetId"=asset.id AND a."albumId"=` + b.bind(q.AlbumID) + `::uuid AND a."isLiked"`
		if q.AlbumLike == "mine" {
			liked += ` AND a."userId"=` + viewer
		}
		b.conditions = append(b.conditions, liked+")")
	}
	if q.Favorite != nil {
		b.conditions = append(b.conditions, `asset."isFavorite"=`+b.bind(*q.Favorite))
	}
	if q.TagID != "" {
		b.conditions = append(b.conditions, `EXISTS(SELECT 1 FROM tag_closure tc JOIN tag_asset ta ON ta."tagId"=tc.id_descendant WHERE ta."assetId"=asset.id AND tc.id_ancestor=`+b.bind(q.TagID)+`::uuid)`)
	}
	if q.Stacked {
		condition := `NOT EXISTS(SELECT 1 FROM stack st WHERE st.id=asset."stackId" AND st."primaryAssetId"!=asset.id`
		if detail && q.AlbumID != "" {
			condition += ` AND EXISTS(SELECT 1 FROM album_asset aa WHERE aa."assetId"=st."primaryAssetId" AND aa."albumId"=` + b.bind(q.AlbumID) + `::uuid)`
		}
		condition += ")"
		if !detail {
			condition = `(asset."stackId" IS NULL OR EXISTS(SELECT 1 FROM stack st WHERE st.id=asset."stackId" AND st."primaryAssetId"=asset.id))`
		}
		// 相簿只共享堆叠成员时，接收者仍应看到该照片；不能依赖未共享的主图，也不泄漏其他成员。
		if shared != "" {
			condition = `((` + shared + `) OR (` + condition + `))`
		}
		b.conditions = append(b.conditions, condition)
	}
	if box := q.Box; box != nil {
		west, south, east, north := b.bind(box.West), b.bind(box.South), b.bind(box.East), b.bind(box.North)
		unwrapped := box.East
		if box.West > box.East {
			unwrapped += 360
		}
		centerLon := math.Mod((box.West+unwrapped)/2+540, 360) - 180
		clat, clon := b.bind((box.South+box.North)/2), b.bind(centerLon)
		center := `ll_to_earth_public(` + clat + `,` + clon + `)`
		radius := `greatest(earth_distance(` + center + `,ll_to_earth_public(` + south + `,` + west + `)),earth_distance(` + center + `,ll_to_earth_public(` + south + `,` + east + `)),earth_distance(` + center + `,ll_to_earth_public(` + north + `,` + west + `)),earth_distance(` + center + `,ll_to_earth_public(` + north + `,` + east + `)))`
		b.conditions = append(b.conditions, `earth_box(`+center+`,`+radius+`) @> ll_to_earth_public(asset_exif.latitude,asset_exif.longitude)`, `asset_exif.latitude>=`+south+` AND asset_exif.latitude<=`+north)
		if box.West <= box.East {
			b.conditions = append(b.conditions, `asset_exif.longitude>=`+west+` AND asset_exif.longitude<=`+east)
		} else {
			b.conditions = append(b.conditions, `(asset_exif.longitude>=`+west+` OR asset_exif.longitude<=`+east+`)`)
		}
	}
	column := `asset."localDateTime"`
	if q.OrderBy == "createdAt" {
		column = timelineAddedAt(q)
		if column == "asset.group_added_at" {
			// 嵌入 asset 层，复杂排除规则再次包装 asset.* 后仍保留同一排序键。
			from = ` FROM (SELECT asset.*, greatest(asset."createdAt", versions.newest) AS group_added_at` + from + ` LEFT JOIN (
    SELECT "stackId",max("createdAt") AS newest FROM asset
    WHERE "ownerId"=` + b.bind(actor.User.ID) + `::uuid AND "stackId" IS NOT NULL AND "deletedAt" IS NULL AND visibility='timeline'
    GROUP BY "stackId"
   ) versions ON versions."stackId"=asset."stackId" AND asset."ownerId"=` + b.bind(actor.User.ID) + `::uuid) asset`
		}
	}
	return b, from + exifJoin, `date_trunc('month',` + column + ` AT TIME ZONE 'UTC')::date`
}

func timelineFilteredFrom(b *searchSQL, from, viewer string, exclusions *domain.CollectionSearch) (string, error) {
	if timelinePeopleOnly(exclusions) {
		if err := b.excludeAlbums(viewer, exclusions); err != nil {
			return "", err
		}
		return collectionFrom(from, b, false), nil
	}
	var rules domain.CollectionSearch
	if exclusions != nil {
		rules.Legacy, rules.Structured = exclusions.Legacy, exclusions.Structured
		basic := *exclusions
		basic.Legacy, basic.Structured = nil, nil
		exclusions = &basic
	}
	if err := b.excludeAlbums(viewer, exclusions); err != nil {
		return "", err
	}
	if len(rules.Legacy)+len(rules.Structured) > 0 {
		// 基础权限与堆叠先筛选，复杂规则复用每行的路径和文件名归一化结果。
		from = ` FROM (SELECT asset.*` + from + ` WHERE ` + strings.Join(b.conditions, " AND ") + ` OFFSET 0) asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`
		b.conditions = nil
		b.pendingBase = 1
		if err := addCollectionRules(b, rules); err != nil {
			return "", err
		}
		if len(b.conditions) == 0 {
			b.conditions = []string{"true"}
		}
	}
	return collectionFrom(from, b, false), nil
}

func timelineCountSQL(actor domain.Actor, q domain.TimelineQuery) (string, []any, error) {
	b, from, bucket := timelineSQL(actor, q, false)
	from, err := timelineFilteredFrom(b, from, actor.User.ID, q.Exclusions)
	if err != nil {
		return "", nil, err
	}
	order := "DESC"
	if q.Order == "asc" {
		order = "ASC"
	}
	return `SELECT month_start::text,total FROM (SELECT ` + bucket + ` AS month_start,count(*)::bigint AS total` + from + ` GROUP BY 1) months ORDER BY month_start ` + order, b.args, nil
}

// TimelineBuckets 在 ctx 下返回 actor/query 的真实月计数；排序值只从固定 asc/desc 分支选择。
func (s *MediaStore) TimelineBuckets(ctx context.Context, actor domain.Actor, q domain.TimelineQuery) ([]domain.TimelineBucketCount, error) {
	statement, args, e := timelineCountSQL(actor, q)
	if e != nil {
		return nil, e
	}
	var rows pgx.Rows
	if q.Exclusions != nil && len(q.Exclusions.Legacy)+len(q.Exclusions.Structured) > 0 {
		// 小型月计数不摊销复杂规则的编译成本。仅本次只读事务关闭 JIT，归还连接时恢复。
		tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, "SET LOCAL jit=off"); err != nil {
			return nil, err
		}
		rows, e = tx.Query(ctx, statement, args...)
	} else {
		rows, e = s.pool.Query(ctx, statement, args...)
	}
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []domain.TimelineBucketCount{}
	for rows.Next() {
		var row domain.TimelineBucketCount
		if e = rows.Scan(&row.Bucket, &row.Count); e != nil {
			return nil, e
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// TimelineBucket 在 ctx 下返回 actor/query/bucket 的原 PostgreSQL 平行数组；不重编码日期、ratio 或空数组。
func (s *MediaStore) TimelineBucket(ctx context.Context, actor domain.Actor, q domain.TimelineQuery, bucket string) ([]byte, error) {
	statement, args, e := timelineBucketSQL(actor, q, bucket)
	if e != nil {
		return nil, e
	}
	var raw string
	if q.Exclusions != nil && len(q.Exclusions.Legacy)+len(q.Exclusions.Structured) > 0 {
		// 月明细也只读较小范围，避免为每个小月份重复编译完整的智能规则。
		tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, "SET LOCAL jit=off"); err != nil {
			return nil, err
		}
		e = tx.QueryRow(ctx, statement, args...).Scan(&raw)
		return []byte(raw), e
	}
	e = s.pool.QueryRow(ctx, statement, args...).Scan(&raw)
	return []byte(raw), e
}

func timelineBucketSQL(actor domain.Actor, q domain.TimelineQuery, bucket string) (string, []any, error) {
	b, from, _ := timelineSQL(actor, q, true)
	if strings.HasPrefix(bucket, "+") || strings.HasPrefix(bucket, "-") {
		bucket = bucket[1:]
	}
	if q.Random {
		if q.SelectedIDs != nil {
			b.conditions = append(b.conditions, "asset.id=ANY("+b.bind(q.SelectedIDs)+"::uuid[])")
		}
	} else {
		target := b.bind(bucket) + "::text"
		if q.OrderBy == "createdAt" {
			b.conditions = append(b.conditions, timelineAddedAt(q)+`>=(`+target+`::timestamp AT TIME ZONE 'UTC')`, timelineAddedAt(q)+`<((`+target+`::timestamp + interval '1 month') AT TIME ZONE 'UTC')`)
		} else {
			// 月桶标识是UTC墙上日期，不能让数据库会话时区把午夜移到前一天或后一天。
			b.conditions = append(b.conditions, `asset."localDateTime">=(`+target+`::timestamp AT TIME ZONE 'UTC')`, `asset."localDateTime"<((`+target+`::timestamp + interval '1 month') AT TIME ZONE 'UTC')`)
		}
	}
	viewer := b.bind(actor.User.ID) + "::uuid"
	// 与详情DTO的JS Date毫秒UTC口径一致；客户端以这些时间固定展示版本，微秒差异会拆开同一远端ID。
	columns := []string{`asset.duration`, `asset.id`, `asset.visibility`, `(asset."isFavorite" AND asset."ownerId"=` + viewer + `) AS "isFavorite"`, `(asset.type='IMAGE') AS "isImage"`, `(asset."deletedAt" IS NOT NULL) AS "isTrashed"`, `asset."livePhotoVideoId"`, `(SELECT motion."fileSizeInByte"::double precision FROM asset_exif motion WHERE motion."assetId"=asset."livePhotoVideoId") AS "livePhotoVideoFileSize"`, `to_char(asset."fileCreatedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "fileCreatedAt"`, `to_char(` + timelineAddedAt(q) + ` AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "createdAt"`, `asset."ownerId"`, `asset_exif."projectionType"`, `coalesce(CASE WHEN asset.height=0 OR asset.width=0 THEN 1 ELSE round(asset.width::numeric/asset.height::numeric,3) END,1) AS ratio`, `asset.status`, `encode(asset.thumbhash,'base64') AS thumbhash`, `extract(epoch FROM (asset."localDateTime" AT TIME ZONE 'UTC'-asset."fileCreatedAt" AT TIME ZONE 'UTC'))::real/3600 AS "localOffsetHours"`}
	names := []string{"duration", "id", "visibility", "isFavorite", "isImage", "isTrashed", "livePhotoVideoId", "livePhotoVideoFileSize", "fileCreatedAt", "localOffsetHours", "createdAt", "ownerId", "projectionType", "ratio", "status", "thumbhash"}
	if !q.MetadataHidden {
		columns = append(columns, `asset_exif.city`, `asset_exif.country`)
		names = append(names, "city", "country")
	}
	if q.Coordinates {
		columns = append(columns, `asset_exif.latitude`, `asset_exif.longitude`)
		names = append(names, "latitude", "longitude")
	}
	if q.Stacked {
		count := `SELECT count(*)::text FROM asset stacked WHERE stacked."stackId"=asset."stackId" AND stacked."deletedAt" IS NULL`
		if q.AlbumID != "" {
			count += ` AND EXISTS(SELECT 1 FROM album_asset aa WHERE aa."assetId"=stacked.id AND aa."albumId"=` + b.bind(q.AlbumID) + `::uuid)`
		} else {
			count += ` AND stacked.visibility='timeline'`
		}
		shared := ""
		if q.SharedAlbums {
			shared = `WHEN asset."ownerId"<>` + viewer + ` AND EXISTS(SELECT 1 FROM album_asset timeline_aa JOIN album timeline_album ON timeline_album.id=timeline_aa."albumId" AND timeline_album."deletedAt" IS NULL JOIN album_user timeline_user ON timeline_user."albumId"=timeline_album.id AND timeline_user."userId"=` + viewer + ` WHERE timeline_aa."assetId"=asset.id) THEN NULL `
		}
		columns = append(columns, `CASE `+shared+`WHEN asset."stackId" IS NOT NULL AND (`+count+`)> '0' THEN ARRAY[asset."stackId"::text,(`+count+`)] END AS stack`)
		names = append(names, "stack")
		if q.Random && q.AlbumID != "" {
			// 随机结果跨月，直接给出该相簿内可展开的堆叠成员，避免为每张图片再查询整月。
			columns = append(columns, `CASE WHEN asset."stackId" IS NOT NULL THEN (SELECT json_agg(stacked.id) FROM asset stacked JOIN album_asset aa ON aa."assetId"=stacked.id WHERE aa."albumId"=`+b.bind(q.AlbumID)+`::uuid AND stacked."stackId"=asset."stackId" AND stacked."deletedAt" IS NULL AND stacked.visibility IN ('archive','timeline')) END AS members`)
			names = append(names, "members")
		}
	}
	aggregates := []string{}
	for _, name := range names {
		if name == "members" {
			aggregates = append(aggregates, `coalesce(json_agg(members),'[]'::json) AS members`)
		} else if name == "stack" {
			aggregates = append(aggregates, `coalesce(json_agg(stack),'[]'::json) AS stack`)
		} else {
			aggregates = append(aggregates, `coalesce(array_agg("`+name+`"),'{}') AS "`+name+`"`)
		}
	}
	direction := "DESC"
	if q.Order == "asc" {
		direction = "ASC"
	}
	dateOrder := `(asset."localDateTime" AT TIME ZONE 'UTC')::date`
	if q.OrderBy == "createdAt" {
		dateOrder = timelineAddedAt(q)
	}
	ordering := dateOrder + ` ` + direction + `,asset."fileCreatedAt" ` + direction + `,asset."originalFileName" ` + direction
	if q.Random {
		ordering = b.shuffleOrder(q.Shuffle) + " LIMIT 60"
	}
	if q.Random {
		if err := b.excludeAlbums(actor.User.ID, q.Exclusions); err != nil {
			return "", nil, err
		}
		from += " WHERE " + strings.Join(b.conditions, " AND ")
	} else {
		var err error
		from, err = timelineFilteredFrom(b, from, actor.User.ID, q.Exclusions)
		if err != nil {
			return "", nil, err
		}
	}
	statement := `WITH cte AS (SELECT ` + strings.Join(columns, ",") + from + ` ORDER BY ` + ordering + `),agg AS (SELECT ` + strings.Join(aggregates, ",") + ` FROM cte) SELECT to_json(agg)::text FROM agg`
	return statement, b.args, nil
}
