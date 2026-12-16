package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// 只取相邻样本的距离判定，不向前端或索引发布经纬度。同一天连拍最多加一次分。
func (s *MediaStore) graphPlaces(ctx context.Context, owner string, edges []domain.PeopleEdge) error {
	var a, b []string
	var refs [][2]int
	for i, e := range edges {
		for j, v := range e.Samples {
			if v.Other != "" {
				a = append(a, v.Other)
				b = append(b, v.Photo)
				refs = append(refs, [2]int{i, j})
			}
		}
	}
	if len(refs) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT t.n FROM unnest($2::uuid[],$3::uuid[]) WITH ORDINALITY t(x,y,n)
 JOIN asset ax ON ax.id=t.x AND ax."ownerId"=$1
 JOIN asset ay ON ay.id=t.y AND ay."ownerId"=$1
 JOIN asset_exif x ON x."assetId"=t.x JOIN asset_exif y ON y."assetId"=t.y
 WHERE (x.latitude<>0 OR x.longitude<>0) AND (y.latitude<>0 OR y.longitude<>0)
 AND power(sin(radians(y.latitude-x.latitude)/2),2)+cos(radians(x.latitude))*cos(radians(y.latitude))*power(sin(radians(y.longitude-x.longitude)/2),2)
 <= power(sin(200.0/12742000),2)`, owner, a, b)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return err
		}
		ref := refs[n-1]
		edges[ref[0]].Samples[ref[1]].Nearby = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i, e := range edges {
		var seen bool
		var day int64
		for _, v := range e.Samples {
			if v.Nearby && (!seen || dayOf(v.At) != day) {
				edges[i].NearbyDays++
				day = dayOf(v.At)
				seen = true
			}
		}
	}
	return nil
}
