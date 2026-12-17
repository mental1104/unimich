package postgres

import (
	"context"
	"slices"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
)

// 一次快照内选取起点、近邻和主题。先走向量索引取有限候选，再核验每一张照片的可见性。
// 传入起点时仅漫游，起点不可见或没有向量时不得换成别的照片。
const storySQL = `WITH tags AS MATERIALIZED (
 SELECT id,array_agg(term ORDER BY term) terms FROM (` + semanticPhotos + `) tagged GROUP BY id
), visible AS MATERIALIZED (
 SELECT a.id,coalesce(a."stackId",a.id) stack,a."localDateTime"::date d,t.terms,
 hashtextextended(a.id::text,$4::bigint) h
 FROM asset a LEFT JOIN tags t ON t.id=a.id
 WHERE ` + exploreVisible + ` AND ` + explorePeople + `
 AND NOT coalesce('screenshot'=ANY(t.terms),false)
), seeds AS MATERIALIZED (
 SELECT v.*,s.embedding FROM visible v JOIN smart_search s ON s."assetId"=v.id
 WHERE ($5::uuid IS NULL OR v.id=$5) ORDER BY h,v.id LIMIT 6
), nearby AS (
 SELECT b.id origin,b.h rank,v.*,n.distance
 FROM seeds b CROSS JOIN LATERAL (
 SELECT s."assetId",s.embedding <=> b.embedding distance FROM smart_search s
 ORDER BY s.embedding <=> b.embedding LIMIT 128
 ) n JOIN visible v ON v.id=n."assetId"
 WHERE v.stack<>b.stack AND v.d<>b.d AND n.distance<=0.20
), picks AS (
 SELECT id origin,h rank,id,stack,d,terms,h,-1::float8 distance FROM seeds
 UNION ALL SELECT * FROM nearby
 UNION ALL (SELECT NULL::uuid,0,v.*,1 FROM visible v
 WHERE $5::uuid IS NULL AND v.terms IS NULL AND v.d<current_date-365 ORDER BY h,id LIMIT 96)
 UNION ALL (SELECT NULL::uuid,0,v.*,2 FROM visible v
 WHERE $5::uuid IS NULL AND v.d<current_date-350 AND
 to_char(v.d,'MMDD') IN (SELECT to_char(current_date+i,'MMDD') FROM generate_series(-7,7)i)
 ORDER BY h,id LIMIT 96)
 UNION ALL (SELECT NULL::uuid,0,v.*,3 FROM visible v WHERE $5::uuid IS NULL AND terms IS NOT NULL ORDER BY h,id LIMIT 512)
)
SELECT coalesce(origin::text,''),p.id::text,stack::text,to_char(d,'YYYY-MM-DD'),terms,distance,extract(epoch from a."updatedAt")::float8 FROM picks p JOIN asset a ON a.id=p.id
ORDER BY rank,origin,distance,h,p.id`

type storyPick struct {
	domain.ExplorePhoto
	stack    string
	terms    []string
	distance float64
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
	rows, err := s.pool.Query(ctx, storySQL, owner, terms, domain.SemanticModel, int64(q.Seed), anchor)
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
		if err = rows.Scan(&origin, &p.ID, &p.stack, &p.Day, &p.terms, &p.distance, &p.Revision); err != nil {
			return domain.SearchPage{}, 0, err
		}
		switch p.distance {
		case 1:
			outside = append(outside, p)
		case 2:
			season = append(season, p)
		case 3:
			topics = append(topics, p)
		default:
			if previous != origin {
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
	return domain.SearchPage{ExploreStories: buildStories(groups, outside, season, topics, anchor != nil)}, 0, nil
}

func buildStories(groups [][]storyPick, outside, season, topics []storyPick, walk bool) []domain.ExploreStory {
	var stories []domain.ExploreStory
	used := map[string]bool{}
	add := func(kind, zh, en string, picks []storyPick, min int) bool {
		story := domain.ExploreStory{Kind: kind, ZH: zh, EN: en}
		days, stacks := map[string]bool{}, map[string]bool{}
		for _, p := range picks {
			if days[p.Day] || used[p.stack] || stacks[p.stack] {
				continue
			}
			days[p.Day], stacks[p.stack] = true, true
			story.Photos = append(story.Photos, p.ExplorePhoto)
			if len(story.Photos) == 6 {
				break
			}
		}
		if len(story.Photos) < min {
			return false
		}
		for key := range stacks {
			used[key] = true
		}
		stories = append(stories, story)
		return true
	}
	if !walk {
		var best []storyPick
		for _, g := range groups {
			start, _ := time.Parse(time.DateOnly, g[0].Day)
			picks := []storyPick{g[0]}
			days := map[string]bool{}
			for _, p := range g[1:] {
				d, _ := time.Parse(time.DateOnly, p.Day)
				if d.Sub(start).Abs() >= 365*24*time.Hour && !days[p.Day] {
					picks = append(picks, p)
					days[p.Day] = true
				}
			}
			if len(picks) > len(best) {
				best = picks
			}
		}
		add("echo", "似曾相识 · 相隔至少一年", "Visual echoes · a year or more apart", best, 2)
		add("season", "往年这两周", "Around this date in past years", season, 2)
		add("outside", "主题之外的旧照片", "Beyond the usual themes", outside, 2)
	}
	for _, g := range groups {
		if !used[g[0].stack] && add("walk", "画面漫游", "Visual journey", g, 2) {
			break
		}
	}
	// 只用正式命中命名，避免把相似度或候选词当成事实。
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
			years := map[string]bool{}
			for _, v := range topics {
				if slices.Contains(v.terms, term) && !used[v.stack] && !years[v.Day[:4]] {
					picks = append(picks, v)
					years[v.Day[:4]] = true
				}
			}
			if add("years", "这些年 · "+c.ZH, c.EN+" through the years", picks, 3) {
				return stories
			}
		}
	}
	return stories
}
