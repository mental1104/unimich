package postgres

import (
	"context"

	"github.com/mental1104/immich/server/internal/ports"
)

// GeoFillHeat 的常拍地点固定使用 0.0004 度网格，地图则随视野细分，最多返回 80×80 个点。
// 两者都不限制拍摄日期，已补位置的照片不能反过来增加热点权重。
func (s *MediaStore) GeoFillHeat(ctx context.Context, owner string, b *ports.GeoHeatBounds) ([]ports.GeoHeatPoint, error) {
	args := []any{owner}
	x, filter := "e.longitude", ""
	bins := "floor(x*2500)::int AS col, floor(latitude*2500)::int AS row"
	limit := "8"
	if b != nil {
		span := b.East - b.West
		filter = ` AND e.latitude BETWEEN $3 AND $5`
		if b.West > b.East {
			// 跨日界线时把西经一侧展开到东经 180 度以东，分格和求中心都沿用展开后的坐标。
			span = (180 - b.West) + (180 + b.East)
			x = `CASE WHEN e.longitude<$2 THEN e.longitude+360 ELSE e.longitude END`
			filter += ` AND (e.longitude>=$2 OR e.longitude<=$4)`
		} else {
			filter += ` AND e.longitude BETWEEN $2 AND $4`
		}
		args = append(args, b.West, b.South, b.East, b.North, span)
		bins = `least(79,floor((x-$2)/$6*80))::int AS col,
 least(79,floor((latitude-$3)/($5-$3)*80))::int AS row`
		limit = "6400"
	}
	// 每格取距离该格平均坐标最近的真实照片，返回它的原始经纬度，重合时按 ID 固定顺序。
	rows, err := s.pool.Query(ctx, `WITH points AS (
 SELECT a.id, e.latitude, e.longitude, `+x+` AS x`+geoFillBase+` AND `+geoFillReference+filter+`
), grid AS (
 SELECT *, `+bins+` FROM points
), cells AS (
 SELECT *, count(*) OVER cell AS n, avg(x) OVER cell AS cx, avg(latitude) OVER cell AS cy
 FROM grid WINDOW cell AS (PARTITION BY col,row)
), samples AS (
 SELECT DISTINCT ON (col,row) id,latitude,longitude,n FROM cells
 ORDER BY col,row,(latitude-cy)^2 + ((x-cx)*cosd(cy))^2,id
)
SELECT id,latitude,longitude,n FROM samples ORDER BY n DESC,id LIMIT `+limit, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := []ports.GeoHeatPoint{}
	for rows.Next() {
		var p ports.GeoHeatPoint
		if err = rows.Scan(&p.ID, &p.Latitude, &p.Longitude, &p.Count); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}
