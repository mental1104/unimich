package postgres

import (
	"github.com/mental1104/immich/server/internal/domain"
	"slices"
	"sort"
)

// 相簿中无人出镜的照片也参与计算间隔。分组、人物自定义排序均不参与推断。
const graphPhotos = `WITH faces AS (
 SELECT f."assetId",array_agg(DISTINCT f."personGroupId"::text ORDER BY f."personGroupId"::text) ids
 FROM asset_face f JOIN person p ON p."personGroupId"=f."personGroupId" AND p."ownerId"=$1
 WHERE ($2::uuid[] IS NULL OR f."assetId"=ANY($2)) AND f."ownerId"=$1 AND f."deletedAt" IS NULL AND f."isVisible" AND f."assetVisibility"='timeline'
 AND f."assetDeletedAt" IS NULL AND NOT p."isHidden"
 AND f."personGroupId" NOT IN (SELECT pref.key::uuid FROM user_metadata m CROSS JOIN LATERAL jsonb_each_text(m.value) pref
 WHERE m."userId"=$1 AND m.key='fork-browse:people-ignored' AND pref.value='true')
 GROUP BY 1 HAVING count(*)<=6
), albums AS (
 SELECT aa."assetId",array_agg(aa."albumId"::text ORDER BY aa."albumId") ids FROM album_asset aa
 JOIN album l ON l.id=aa."albumId" AND l."deletedAt" IS NULL
 JOIN album_user au ON au."albumId"=l.id AND au."userId"=$1 WHERE ($2::uuid[] IS NULL OR aa."assetId"=ANY($2)) GROUP BY 1
)
SELECT a.id::text,extract(epoch from a."fileCreatedAt")::bigint,f.ids,l.ids
FROM asset a LEFT JOIN faces f ON f."assetId"=a.id LEFT JOIN albums l ON l."assetId"=a.id
WHERE ($2::uuid[] IS NULL OR a.id=ANY($2)) AND a."ownerId"=$1 AND a.visibility='timeline' AND a.status='active' AND a."deletedAt" IS NULL
AND NOT a."isOffline" AND a.type='IMAGE' AND (f.ids IS NOT NULL OR l.ids IS NOT NULL)
ORDER BY a."fileCreatedAt",a.id`

type graphPhoto struct {
	ID             string
	At             int64
	People, Albums []string
}
type appearance struct {
	who   string
	photo graphPhoto
}

const temporalWindow = 300

// 最近五分钟出现的人太多时，避免把活动现场的人两两连线。
const temporalLimit = 8

type graphBuilder struct {
	timeline    []appearance
	recent      map[string][]graphPhoto
	index       map[[3]string]int
	first, last []int64
	edges       []domain.PeopleEdge
}

func newGraphBuilder() *graphBuilder {
	return &graphBuilder{recent: make(map[string][]graphPhoto), index: make(map[[3]string]int), edges: []domain.PeopleEdge{}}
}

func (g *graphBuilder) add(p graphPhoto) {
	// 同一张照片在多个相簿出现时，每对人物只记一次。连拍只贡献一次事件。
	record := func(kind, a, b, other string, gap int64) {
		if a == b {
			return
		}
		key := [3]string{kind, a, b}
		i, ok := g.index[key]
		if !ok {
			i = len(g.edges)
			g.index[key] = i
			g.edges = append(g.edges, domain.PeopleEdge{From: a, To: b, Kind: kind})
			g.first = append(g.first, p.At)
			g.last = append(g.last, 0)
		}
		e := &g.edges[i]
		if e.Photo == p.ID {
			return
		}
		if e.Count == 0 || p.At-g.last[i] > 1800 {
			e.Events++
		}
		g.last[i] = p.At
		e.Count++
		e.Days = 1
		e.Samples = append(e.Samples, domain.PeopleSample{Photo: p.ID, Other: other, At: p.At, GapSeconds: gap})
		e.Photo = p.ID
		e.Other = other
		e.GapSeconds = gap
	}
	for i, a := range p.People {
		for _, b := range p.People[i+1:] {
			record("together", a, b, "", 0)
		}
	}
	for _, album := range p.Albums {
		history := g.recent[album]
		for i := len(history) - 1; i >= 0; i-- {
			prev := history[i]
			if p.At-prev.At > 900 {
				break
			}
			if p.At == prev.At || len(prev.People) == 0 {
				continue
			}
			for _, a := range prev.People {
				for _, b := range p.People {
					record("near", a, b, prev.ID, p.At-prev.At)
				}
			}
			break
		}
		if len(history) == 5 {
			history = history[1:]
		}
		g.recent[album] = append(history, p)
	}
	g.timeNeighbors(p, record)
}

// 只保留每个人最近一次出现。不同相簿、无相簿、穿插无人照片时也能找到线索。
func (g *graphBuilder) timeNeighbors(p graphPhoto, record func(string, string, string, string, int64)) {
	if len(p.People) == 0 {
		return
	}
	g.timeline = slices.DeleteFunc(g.timeline, func(a appearance) bool { return p.At-a.photo.At > temporalWindow || slices.Contains(p.People, a.who) })
	if record != nil && len(g.timeline)+len(p.People) <= temporalLimit {
		for _, a := range g.timeline {
			if p.At <= a.photo.At {
				continue
			}
			for _, b := range p.People {
				if slices.Contains(a.photo.People, b) {
					continue
				}
				// 同一目标照片已有相簿邻片证据时只记录较强的那条。
				if i, ok := g.index[[3]string{"near", a.who, b}]; ok && g.edges[i].Photo == p.ID {
					continue
				}
				record("time", a.who, b, a.photo.ID, p.At-a.photo.At)
			}
		}
	}
	for _, who := range p.People {
		g.timeline = append(g.timeline, appearance{who, p})
	}
	if len(g.timeline) > temporalLimit+1 {
		g.timeline = g.timeline[len(g.timeline)-temporalLimit-1:]
	}
}

// 按 UTC 日保留局部汇总，跨日补前 15 分钟的邻片，合并时修正跨日连拍。
type graphDay struct {
	Samples     [][]domain.PeopleSample
	Edges       []domain.PeopleEdge
	First, Last []int64
}
type graphSnapshot struct {
	TimeLinks       bool
	EvidenceVersion int
	Cursor          string
	Ignored         []string
	Photos          map[string]graphPhoto
	Days            map[int64]graphDay
}

func dayOf(t int64) int64 {
	if t < 0 {
		return (t - 86399) / 86400
	}
	return t / 86400
}

func (s *graphSnapshot) update(changes map[string]graphPhoto) int {
	if s.Photos == nil {
		s.Photos = map[string]graphPhoto{}
		s.Days = map[int64]graphDay{}
	}
	dirty := map[int64]bool{}
	// 旧版只需从已有快照补算时间线，无需再次查询全库。
	if !s.TimeLinks || s.EvidenceVersion != 1 {
		s.EvidenceVersion = 1
		for _, p := range s.Photos {
			dirty[dayOf(p.At)] = true
		}
		s.TimeLinks = true
	}
	mark := func(t int64) { dirty[dayOf(t)] = true; dirty[dayOf(t+900)] = true }
	for id, p := range changes {
		old := s.Photos[id]
		if old.ID == p.ID && old.At == p.At && slices.Equal(old.People, p.People) && slices.Equal(old.Albums, p.Albums) {
			continue
		}
		if old.ID != "" {
			mark(old.At)
			delete(s.Photos, id)
		}
		if p.ID != "" {
			mark(p.At)
			s.Photos[id] = p
		}
	}
	if len(dirty) == 0 {
		return 0
	}
	groups := map[int64][]graphPhoto{}
	for _, p := range s.Photos {
		d := dayOf(p.At)
		if dirty[d] {
			groups[d] = append(groups[d], p)
		}
		if dirty[d+1] && dayOf(p.At+900) > d {
			groups[d+1] = append(groups[d+1], p)
		}
	}
	for d := range dirty {
		rows := groups[d]
		sort.Slice(rows, func(i, j int) bool { a, b := rows[i], rows[j]; return a.At < b.At || a.At == b.At && a.ID < b.ID })
		g := newGraphBuilder()
		for _, p := range rows {
			if dayOf(p.At) < d {
				g.timeNeighbors(p, nil)
				for _, album := range p.Albums {
					h := append(g.recent[album], p)
					g.recent[album] = h[max(0, len(h)-5):]
				}
				continue
			}
			g.add(p)
		}
		if len(g.edges) == 0 {
			delete(s.Days, d)
		} else {
			samples := make([][]domain.PeopleSample, len(g.edges))
			for i := range g.edges {
				samples[i] = g.edges[i].Samples
				g.edges[i].Samples = nil
			}
			s.Days[d] = graphDay{samples, g.edges, g.first, g.last}
		}
	}
	return len(dirty)
}

func (s *graphSnapshot) edges() []domain.PeopleEdge {
	days := make([]int64, 0, len(s.Days))
	for d := range s.Days {
		days = append(days, d)
	}
	slices.Sort(days)
	g := newGraphBuilder()
	for _, d := range days {
		part := s.Days[d]
		for i, e := range part.Edges {
			if i < len(part.Samples) {
				e.Samples = part.Samples[i]
			}
			key := [3]string{e.Kind, e.From, e.To}
			j, ok := g.index[key]
			if !ok {
				g.index[key] = len(g.edges)
				e.Samples = slices.Clone(e.Samples)
				g.edges = append(g.edges, e)
				g.last = append(g.last, part.Last[i])
				continue
			}
			prev := g.edges[j]
			e.Samples = append(prev.Samples, e.Samples...)
			e.Days += prev.Days
			e.Count += prev.Count
			e.Events += prev.Events
			if part.First[i]-g.last[j] <= 1800 {
				e.Events--
			}
			g.edges[j] = e
			g.last[j] = part.Last[i]
		}
	}
	return g.edges
}
