package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.GeoFillStore = (*MediaStore)(nil)

// 照片资格在浏览和事务内共用。半对经纬度、人工编辑锁和补位历史都不能当作缺失位置。
const (
	geoFillOwner = `a."ownerId"=$1 AND a.type='IMAGE' AND a.visibility='timeline'
 AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"`
	geoFillCamera = `concat_ws(' ',nullif(trim(e.make),''),nullif(trim(e.model),''))`
	geoFillBase   = ` FROM asset a JOIN asset_exif e ON e."assetId"=a.id
 LEFT JOIN asset_metadata m ON m."assetId"=a.id AND m.key='fork.geo-fill'
 WHERE ` + geoFillOwner
	geoFillFrom    = geoFillBase + ` AND isfinite(e."dateTimeOriginal") AND isfinite(a."localDateTime")`
	geoFillMissing = `e.latitude IS NULL AND e.longitude IS NULL
 AND NOT coalesce(e."lockedProperties" && ARRAY['latitude','longitude','fork.geo-fill']::varchar[],false)
 AND (e.iso>0 OR e."fNumber">0 OR e."focalLength">0 OR nullif(trim(e."exposureTime"),'') IS NOT NULL)`
	geoFillPoint = `e.latitude BETWEEN -90 AND 90 AND e.longitude BETWEEN -180 AND 180
 AND (e.latitude<>0 OR e.longitude<>0)`
	geoFillReference = geoFillPoint + ` AND m."assetId" IS NULL
 AND NOT coalesce('fork.geo-fill'=ANY(e."lockedProperties"),false)`
	geoFillMatched = geoFillPoint + `
 AND 'fork.geo-fill'=ANY(e."lockedProperties")
 AND NOT (e."lockedProperties" && ARRAY['latitude','longitude']::varchar[])
 AND m.value->'latitude'=to_jsonb(e.latitude) AND m.value->'longitude'=to_jsonb(e.longitude)
 AND jsonb_typeof(m.value->'embedded')='boolean' AND nullif(m.value->>'batch','') IS NOT NULL`
)

// GeoFillOptions 仅取可补和已补的相机与时间线年份，不混入共享照片或仅供参考的设备。
func (s *MediaStore) GeoFillOptions(ctx context.Context, owner string) (ports.GeoFillOptions, error) {
	var options ports.GeoFillOptions
	err := s.pool.QueryRow(ctx, `SELECT
 coalesce(array_agg(DISTINCT camera ORDER BY camera) FILTER (WHERE camera<>''),'{}'),
 coalesce(array_agg(DISTINCT year ORDER BY year DESC),'{}')
 FROM (SELECT `+geoFillCamera+` AS camera,
 extract(year FROM a."localDateTime" AT TIME ZONE 'UTC')::int AS year`+geoFillFrom+
		` AND ((m."assetId" IS NULL AND `+geoFillMissing+`) OR (`+geoFillMatched+`))) options`, owner).
		Scan(&options.Cameras, &options.Years)
	return options, err
}

// GeoFillList 以原拍摄时刻和 ID 联合翻页；同一微秒连拍和上一页刚被确认都不会导致跳项。
func (s *MediaStore) GeoFillList(ctx context.Context, owner string, query ports.GeoFillQuery) (ports.GeoFillPage, error) {
	page := ports.GeoFillPage{Items: []ports.GeoFillPhoto{}}
	b := searchSQL{args: []any{owner}}
	limit := 200
	switch query.Mode {
	case "missing":
		b.conditions = append(b.conditions, `m."assetId" IS NULL`, geoFillMissing)
	case "filled":
		b.conditions = append(b.conditions, geoFillMatched)
	case "references":
		if !query.From.Before(query.Until) || query.From.IsZero() {
			return page, &domain.Fault{Kind: domain.Invalid, Message: "Invalid reference dates"}
		}
		limit = 1000
		// 补过位置的照片不再作为参考，避免错误地点在多组照片中相互强化。
		b.conditions = append(b.conditions, geoFillReference,
			`e."dateTimeOriginal">=`+b.bind(query.From), `e."dateTimeOriginal"<`+b.bind(query.Until))
	default:
		return page, &domain.Fault{Kind: domain.Invalid, Message: "Invalid location list"}
	}
	if query.Camera != "" {
		b.conditions = append(b.conditions, geoFillCamera+"="+b.bind(query.Camera))
	}
	if query.AlbumID != "" {
		b.conditions = append(b.conditions, `EXISTS (SELECT 1 FROM album_asset aa
 JOIN album al ON al.id=aa."albumId" AND al."deletedAt" IS NULL
 JOIN album_user au ON au."albumId"=al.id AND au."userId"=$1
 WHERE aa."assetId"=a.id AND aa."albumId"=`+b.bind(query.AlbumID)+")")
	}
	if query.Year != 0 {
		start := time.Date(query.Year, 1, 1, 0, 0, 0, 0, time.UTC)
		b.conditions = append(b.conditions, `a."localDateTime">=`+b.bind(start), `a."localDateTime"<`+b.bind(start.AddDate(1, 0, 0)))
	}
	if query.Cursor != "" {
		raw, id, ok := strings.Cut(query.Cursor, "|")
		taken, err := time.Parse(time.RFC3339Nano, raw)
		var uuid pgtype.UUID
		if !ok || err != nil || uuid.Scan(id) != nil || uuid.String() != id {
			return page, &domain.Fault{Kind: domain.Invalid, Message: "Invalid location cursor"}
		}
		b.conditions = append(b.conditions, `(e."dateTimeOriginal",a.id)<(`+b.bind(taken)+","+b.bind(uuid)+")")
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id,e."dateTimeOriginal",a."localDateTime",`+geoFillCamera+`,a."originalFileName",
 e.iso,CASE WHEN e."fNumber">0 AND e."fNumber"<'Infinity'::float8 THEN e."fNumber" END,
 e.latitude,e.longitude,coalesce(m.value->>'batch',''),(m.value->>'embedded')::boolean`+geoFillFrom+
		" AND "+strings.Join(b.conditions, " AND ")+` ORDER BY e."dateTimeOriginal" DESC,a.id DESC LIMIT `+b.bind(limit+1), b.args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == limit {
			last := page.Items[limit-1]
			page.NextCursor = last.TakenAt + "|" + last.ID
			break
		}
		var photo ports.GeoFillPhoto
		var taken, local time.Time
		if err = rows.Scan(&photo.ID, &taken, &local, &photo.Camera, &photo.FileName, &photo.ISO, &photo.FNumber,
			&photo.Latitude, &photo.Longitude, &photo.Batch, &photo.Embedded); err != nil {
			return page, err
		}
		photo.TakenAt = taken.UTC().Format(time.RFC3339Nano)
		photo.LocalDateTime = local.UTC().Format("2006-01-02T15:04:05")
		page.Items = append(page.Items, photo)
	}
	return page, rows.Err()
}
