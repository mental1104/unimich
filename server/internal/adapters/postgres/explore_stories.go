package postgres

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// 一次快照内选取起点、近邻和主题。先走向量索引取有限候选，再核验每一张照片的可见性。
// 传入起点时仅漫游，起点不可见或没有向量时不得换成别的照片。
const storySQL = `WITH activity AS MATERIALIZED (
 SELECT value FROM user_metadata WHERE "userId"=$1 AND key='` + storyHistoryKey + `' AND $6::boolean
), sent AS (
 SELECT DISTINCT (item #>> '{}')::uuid id FROM activity,
 jsonb_path_query(value,'$.sent[*][*]') item
), opened AS (
 SELECT id::uuid id,min(ord) position FROM activity,
 jsonb_array_elements_text(value->'opened') WITH ORDINALITY t(id,ord) GROUP BY id
), tags AS MATERIALIZED (
 SELECT id,array_agg(term ORDER BY term) terms FROM (` + semanticPhotos + `) tagged GROUP BY id
), screens AS (
 SELECT m.asset FROM fork_semantic_match m
 JOIN fork_semantic_recipe r ON r.id=m.term AND r.epoch=m.epoch
 JOIN fork_semantic_state st ON st.asset=m.asset AND st.model=$3
 JOIN asset a ON a.id=m.asset AND a.checksum=st.image AND a."ownerId"=$1
 WHERE m.term IN ('video_game','chat_screenshot','screenshot','document')
 AND NOT EXISTS (SELECT FROM fork_semantic_feedback f WHERE f.owner=$1 AND f.asset=m.asset AND f.term=m.term AND NOT f.confirmed)
), visible AS MATERIALIZED (
 SELECT a.id,coalesce(a."stackId",a.id) stack,a."localDateTime"::date d,t.terms,
 hashtextextended(a.id::text,$4::bigint) h,sent.id IS NOT NULL seen,
 (nullif(e.model,'') IS NOT NULL OR (hashtextextended(a.id::text,$4::bigint # 9283) & 7)=0) camera,
 coalesce(o.position,CASE WHEN a."isFavorite" AND $6 THEN 13 END) interest
 FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN tags t ON t.id=a.id LEFT JOIN sent ON sent.id=a.id LEFT JOIN opened o ON o.id=a.id
 WHERE ` + exploreVisible + ` AND ` + explorePeople + `
 AND NOT coalesce('screenshot'=ANY(t.terms),false)
 AND a.id NOT IN (SELECT asset FROM screens WHERE asset IS NOT NULL)
), starts AS (
 (SELECT v.*,false personal FROM visible v WHERE ($5::uuid IS NULL OR v.id=$5)
 AND EXISTS(SELECT FROM smart_search s WHERE s."assetId"=v.id)
 ORDER BY seen,camera DESC,h,id LIMIT 10)
 UNION ALL
 (SELECT v.*,true personal FROM visible v WHERE $5 IS NULL AND interest IS NOT NULL
 ORDER BY interest,h,id LIMIT 3)
), seeds AS MATERIALIZED (
 SELECT v.*,s.embedding FROM starts v JOIN smart_search s ON s."assetId"=v.id
), nearby AS (
 SELECT b.id origin,CASE WHEN b.personal THEN b.interest ELSE b.h END rank,v.*,b.personal,n.distance
 FROM seeds b CROSS JOIN LATERAL (
 SELECT s."assetId",s.embedding <=> b.embedding distance FROM smart_search s
 ORDER BY s.embedding <=> b.embedding LIMIT 128
 ) n JOIN visible v ON v.id=n."assetId"
 WHERE v.stack<>b.stack AND v.d<>b.d AND n.distance BETWEEN 0.025 AND 0.20
), picks AS (
 SELECT id origin,CASE WHEN personal THEN interest ELSE h END rank,id,stack,d,terms,h,seen,camera,interest,personal,-1::float8 distance FROM seeds
 UNION ALL SELECT * FROM nearby
 UNION ALL (SELECT NULL::uuid,0,v.*,false,1 FROM visible v
 WHERE $5 IS NULL AND v.terms IS NULL AND v.d<current_date-365 ORDER BY seen,camera DESC,h,id LIMIT 60)
 UNION ALL (SELECT NULL::uuid,0,v.*,false,2 FROM visible v
 WHERE $5 IS NULL AND v.d<current_date-350 AND
 to_char(v.d,'MMDD') IN (SELECT to_char(current_date+i,'MMDD') FROM generate_series(-7,7)i)
 ORDER BY seen,camera DESC,h,id LIMIT 60)
 UNION ALL (SELECT NULL::uuid,0,v.*,false,3 FROM visible v WHERE $5 IS NULL AND terms IS NOT NULL ORDER BY seen,camera DESC,h,id LIMIT 256)
)
SELECT coalesce(origin::text,''),p.id::text,stack::text,to_char(d,'YYYY-MM-DD'),terms,distance,
 extract(epoch from a."updatedAt")::float8,p.personal,p.seen,s.embedding::real[]
 FROM picks p JOIN asset a ON a.id=p.id LEFT JOIN smart_search s ON s."assetId"=p.id
 ORDER BY personal,rank,origin,(distance<0) DESC,seen,(camera AND $5 IS NULL) DESC,distance,h,p.id`

type storyPick struct {
	domain.ExplorePhoto
	stack          string
	terms          []string
	distance       float64
	personal, seen bool
	vector         []float32
}

func (s *MediaStore) exploreStories(ctx context.Context, owner string, q *domain.ExploreQuery) (domain.SearchPage, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var terms []string
	for _, c := range domain.Concepts {
		if c.Formal < 1 {
			terms = append(terms, c.ID)
		}
	}
	var anchor any
	if q.Anchor != "" {
		anchor = q.Anchor
	}
	rows, err := s.pool.Query(ctx, storySQL, owner, terms, domain.SemanticModel, int64(q.Seed), anchor, q.Personalize)
	if err != nil {
		return domain.SearchPage{}, 0, err
	}
	defer rows.Close()
	var groups [][]storyPick
	var previous string
	var outside, season, topics []storyPick
	for rows.Next() {
		var origin string
		var p storyPick
		if err = rows.Scan(&origin, &p.ID, &p.stack, &p.Day, &p.terms, &p.distance, &p.Revision, &p.personal, &p.seen, &p.vector); err != nil {
			return domain.SearchPage{}, 0, err
		}
		normalizeStoryVector(p.vector)
		switch p.distance {
		case 1:
			outside = append(outside, p)
		case 2:
			season = append(season, p)
		case 3:
			topics = append(topics, p)
		default:
			if previous != origin || p.distance < 0 {
				groups = append(groups, nil)
				previous = origin
			}
			i := len(groups) - 1
			groups[i] = append(groups[i], p)
		}
	}
	if err = rows.Err(); err != nil {
		return domain.SearchPage{}, 0, err
	}
	stories := buildStories(groups, outside, season, topics, anchor != nil)
	if q.Personalize && (anchor == nil || len(groups) > 0) {
		if err := s.rememberStories(ctx, owner, q.Anchor, stories); err != nil && ctx.Err() == nil {
			slog.Warn("Could not update exploration history")
		}
	}
	return domain.SearchPage{ExploreStories: stories}, 0, nil
}

// CLIP 模型不保证单位长度。只在请求内比较有限候选，不把向量写入历史或客户端。
func normalizeStoryVector(v []float32) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return
	}
	scale := float32(1 / math.Sqrt(sum))
	for i := range v {
		v[i] *= scale
	}
}

func visuallyRepeated(v []float32, selected []storyPick) bool {
	if len(v) == 0 {
		return false
	}
	for _, p := range selected {
		if len(p.vector) != len(v) {
			continue
		}
		var similarity float32
		for i, x := range v {
			similarity += x * p.vector[i]
		}
		if similarity >= 0.975 {
			return true
		}
	}
	return false
}

type storySelection struct {
	stories  []domain.ExploreStory
	selected []storyPick
}

// 先验证整组，未成组的候选仍可参与其他推荐。漫游不能用别的照片替换起点。
func (s *storySelection) choose(picks []storyPick, period int) []storyPick {
	chosen := make([]storyPick, 0, 6)
	dates, stacks := map[string]bool{}, map[string]bool{}
	for _, p := range s.selected {
		stacks[p.stack] = true
	}
	for _, p := range picks {
		if len(p.Day) < period || stacks[p.stack] || dates[p.Day[:period]] || visuallyRepeated(p.vector, s.selected) || visuallyRepeated(p.vector, chosen) {
			continue
		}
		dates[p.Day[:period]], stacks[p.stack] = true, true
		chosen = append(chosen, p)
		if len(chosen) == 6 {
			break
		}
	}
	return chosen
}

func (s *storySelection) add(kind, zh, en string, chosen []storyPick, minimum int) bool {
	if len(chosen) < minimum {
		return false
	}
	story := domain.ExploreStory{Kind: kind, ZH: zh, EN: en}
	for _, p := range chosen {
		story.Photos = append(story.Photos, p.ExplorePhoto)
	}
	s.stories = append(s.stories, story)
	s.selected = append(s.selected, chosen...)
	return true
}

func buildStories(groups [][]storyPick, outside, season, topics []storyPick, walk bool) []domain.ExploreStory {
	var s storySelection
	if walk {
		if len(groups) > 0 {
			s.add("walk", "画面漫游", "Visual journey", s.choose(groups[0], 10), 2)
		}
		return s.stories
	}
	var echoes []storyPick
	var interests [][]storyPick
	for _, g := range groups {
		if g[0].personal {
			var matches []storyPick
			for _, p := range g[1:] {
				if !p.seen && p.distance <= 0.16 {
					matches = append(matches, p)
				}
			}
			interests = append(interests, matches)
			continue
		}
		start, err := time.Parse(time.DateOnly, g[0].Day)
		if err != nil {
			continue
		}
		picks := []storyPick{g[0]}
		for _, p := range g[1:] {
			d, err := time.Parse(time.DateOnly, p.Day)
			if err == nil && d.Sub(start).Abs() >= 365*24*time.Hour {
				picks = append(picks, p)
			}
		}
		if chosen := s.choose(picks, 10); len(chosen) > len(echoes) {
			echoes = chosen
		}
	}
	s.add("echo", "似曾相识 · 相隔至少一年", "Visual echoes · a year or more apart", echoes, 2)
	// 每个兴趣起点轮流取一张，避免一次点选占满整组。
	var personal []storyPick
	for i := 0; ; i++ {
		before := len(personal)
		for _, matches := range interests {
			if i < len(matches) {
				personal = append(personal, matches[i])
			}
		}
		if before == len(personal) {
			break
		}
	}
	s.add("personal", "从你点开或收藏的照片出发", "Inspired by your picks and favorites", s.choose(personal, 10), 2)

	// 不依赖正式词表，从独立月份反复出现的视觉邻域里挑选代表画面。
	var recurring []storyPick
	for _, g := range groups {
		if g[0].personal {
			continue
		}
		var picks []storyPick
		for _, p := range g {
			if p.distance <= 0.14 {
				picks = append(picks, p)
			}
		}
		chosen := s.choose(picks, 7)
		if len(chosen) > len(recurring) && chosen[0].ID == g[0].ID {
			recurring = chosen
		}
	}
	s.add("recurring", "你常拍的画面", "Scenes you return to", recurring, 4)
	s.add("season", "往年这两周", "Around this date in past years", s.choose(season, 10), 2)
	s.add("outside", "主题之外的旧照片", "Beyond the usual themes", s.choose(outside, 10), 2)
	for _, g := range groups {
		if g[0].personal {
			continue
		}
		chosen := s.choose(g, 10)
		if len(chosen) > 0 && chosen[0].ID == g[0].ID && s.add("walk", "画面漫游", "Visual journey", chosen, 2) {
			break
		}
	}
	seen := map[string]bool{}
	for _, p := range topics {
		for _, term := range p.terms {
			if seen[term] {
				continue
			}
			seen[term] = true
			c, ok := domain.SemanticTopic("semantic:" + term)
			if !ok {
				continue
			}
			var picks []storyPick
			for _, v := range topics {
				if slices.Contains(v.terms, term) {
					picks = append(picks, v)
				}
			}
			if s.add("years", "这些年 · "+c.ZH, c.EN+" through the years", s.choose(picks, 4), 3) {
				return s.stories
			}
		}
	}
	return s.stories
}
