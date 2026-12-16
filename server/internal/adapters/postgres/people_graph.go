package postgres

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// 相簿中无人出镜的照片也参与计算间隔。分组、人物自定义排序均不参与推断。
const graphPhotos = `WITH faces AS (
 SELECT f."assetId",array_agg(DISTINCT f."personGroupId"::text ORDER BY f."personGroupId"::text) ids
 FROM asset_face f JOIN person p ON p."personGroupId"=f."personGroupId" AND p."ownerId"=$1
 WHERE f."ownerId"=$1 AND f."deletedAt" IS NULL AND f."isVisible" AND f."assetVisibility"='timeline'
 AND f."assetDeletedAt" IS NULL AND NOT p."isHidden"
 AND f."personGroupId" NOT IN (SELECT pref.key::uuid FROM user_metadata m CROSS JOIN LATERAL jsonb_each_text(m.value) pref
 WHERE m."userId"=$1 AND m.key='fork-browse:people-ignored' AND pref.value='true')
 GROUP BY 1 HAVING count(*)<=6
), albums AS (
 SELECT aa."assetId",array_agg(aa."albumId"::text ORDER BY aa."albumId") ids FROM album_asset aa
 JOIN album l ON l.id=aa."albumId" AND l."deletedAt" IS NULL
 JOIN album_user au ON au."albumId"=l.id AND au."userId"=$1 GROUP BY 1
)
SELECT a.id::text,extract(epoch from a."fileCreatedAt")::bigint,f.ids,l.ids
FROM asset a LEFT JOIN faces f ON f."assetId"=a.id LEFT JOIN albums l ON l."assetId"=a.id
WHERE a."ownerId"=$1 AND a.visibility='timeline' AND a.status='active' AND a."deletedAt" IS NULL
AND NOT a."isOffline" AND a.type='IMAGE' AND (f.ids IS NOT NULL OR l.ids IS NOT NULL)
ORDER BY a."fileCreatedAt",a.id`

type graphPhoto struct {
	id             string
	at             int64
	people, albums []string
}
type graphBuilder struct {
	recent map[string][]graphPhoto
	index  map[[3]string]int
	last   []int64
	edges  []domain.PeopleEdge
}

func newGraphBuilder() *graphBuilder {
	return &graphBuilder{recent: make(map[string][]graphPhoto), index: make(map[[3]string]int), edges: []domain.PeopleEdge{}}
}

func (g *graphBuilder) add(p graphPhoto) {
	// 同一张照片在多个相簿出现时，每对人物只记一次。连拍只贡献一次事件。
	record := func(kind, a, b, other string) {
		if a == b {
			return
		}
		key := [3]string{kind, a, b}
		i, ok := g.index[key]
		if !ok {
			i = len(g.edges)
			g.index[key] = i
			g.edges = append(g.edges, domain.PeopleEdge{From: a, To: b, Kind: kind})
			g.last = append(g.last, 0)
		}
		e := &g.edges[i]
		if e.Photo == p.id {
			return
		}
		if e.Count == 0 || p.at-g.last[i] > 1800 {
			e.Events++
		}
		g.last[i] = p.at
		e.Count++
		e.Photo = p.id
		e.Other = other
	}
	for i, a := range p.people {
		for _, b := range p.people[i+1:] {
			record("together", a, b, "")
		}
	}
	for _, album := range p.albums {
		history := g.recent[album]
		for i := len(history) - 1; i >= 0; i-- {
			prev := history[i]
			if p.at-prev.at > 900 {
				break
			}
			if p.at == prev.at || len(prev.people) == 0 {
				continue
			}
			for _, a := range prev.people {
				for _, b := range p.people {
					record("near", a, b, prev.id)
				}
			}
			break
		}
		if len(history) == 5 {
			history = history[1:]
		}
		g.recent[album] = append(history, p)
	}
}

func (s *MediaStore) PeopleGraph(ctx context.Context, owner string) ([]domain.PeopleEdge, error) {
	rows, err := s.pool.Query(ctx, graphPhotos, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	g := newGraphBuilder()
	for rows.Next() {
		var p graphPhoto
		if err := rows.Scan(&p.id, &p.at, &p.people, &p.albums); err != nil {
			return nil, err
		}
		g.add(p)
	}
	return g.edges, rows.Err()
}
