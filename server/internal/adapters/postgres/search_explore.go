package postgres

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"golang.org/x/sync/singleflight"
)

const exploreVisible = `a."ownerId"=$1 AND a.visibility='timeline' AND a.type='IMAGE'
 AND a."deletedAt" IS NULL AND a.status='active' AND NOT a."isOffline"`

// 人物排除在每次取结果时生效，不写入主题缓存。恢复显示时无需重建目录。
const explorePeople = `NOT EXISTS (
 SELECT FROM asset_face face
 WHERE face."assetId"=a.id AND face."deletedAt" IS NULL AND face."isVisible"
 AND face."personGroupId" IN (
  SELECT pref.key::uuid FROM user_metadata m CROSS JOIN LATERAL jsonb_each_text(m.value) pref
  WHERE m."userId"=$1 AND m.key='fork-browse:people-timeline' AND pref.value='true'
 ))`

var exploreNames = [...]string{"night", "portrait", "mountains", "snow", "water", "plants", "animals", "architecture", "food"}
var exploreSamples = [...]string{"城市夜色", "人像照片", "山川与雪山", "", "江河湖海", "花草植物", "动物与飞鸟", "建筑与古迹", "美食与餐桌"}

// 在库中一次性计算各主题和负例的最佳余弦相似度，不以近邻检索的前 N 条当作全集。
// 转换后的向量只在本行复用，避免每个参考点都重新读取外置的向量值。
var exploreScores = func() string {
	groups := [][]int{{0, 18}, {1, 13, 14}, {2}, {3}, {4, 17}, {5, 20}, {6, 15, 16}, {7, 19}, {8}, {9, 10, 11, 12}}
	var columns []string
	for _, indices := range groups {
		var scores []string
		for _, i := range indices {
			scores = append(scores, fmt.Sprintf("1-(v <=> $%d::vector)", i+3))
		}
		columns = append(columns, "greatest("+strings.Join(scores, ",")+")::real")
	}
	return "SELECT id,revision,ARRAY[" + strings.Join(columns, ",") + "] FROM (" +
		`SELECT a.id::text AS id,s.xmin::text AS revision,s.embedding::real[]::vector AS v
 FROM asset a JOIN smart_search s ON s."assetId"=a.id
 WHERE ` + exploreVisible + ` AND ($2::uuid[] IS NULL OR a.id=ANY($2::uuid[])) OFFSET 0) AS src`
}()

func exploreMask(scores []float32) uint16 {
	if len(scores) != len(exploreNames)+1 {
		return 0
	}
	best := float32(-1)
	for _, score := range scores {
		if math.IsNaN(float64(score)) || math.IsInf(float64(score), 0) {
			return 0
		}
		best = max(best, score)
	}
	// 接近最高分且胜过负例的画面可以同时命中多类。低相关图片仅在全部照片中浏览。
	var mask uint16
	for i, score := range scores[:len(exploreNames)] {
		if score >= -0.045 && score >= best-0.012 && score > scores[len(exploreNames)]+0.01 {
			mask |= 1 << i
		}
	}
	return mask
}

type exploreMatch struct {
	revision       string
	mask, assigned uint16
}
type exploreCatalog struct {
	at      time.Time
	matches map[string]exploreMatch
	members map[string][]string
}
type exploreCache struct {
	mu      sync.Mutex
	entries map[string]*exploreCatalog
	flights singleflight.Group
}

// 缓存只复用同账号、同模型和同一向量版本的判断。每次进探索检查新上传与重算，翻页单独核验权限。
func (s *MediaStore) exploreCatalogFor(ctx context.Context, owner string, q *domain.ExploreQuery) (*exploreCatalog, error) {
	c := &s.exploreCache
	key := owner + "\x00" + q.Model
	c.mu.Lock()
	old := c.entries[key]
	c.mu.Unlock()
	if old != nil && q.Mode != "covers" && time.Since(old.at) < 5*time.Minute {
		return old, nil
	}
	work := c.flights.DoChan(key, func() (any, error) {
		fresh, err := s.buildExploreCatalog(ctx, owner, q, old)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.entries == nil {
			c.entries = make(map[string]*exploreCatalog)
		}
		if len(c.entries) >= 4 && c.entries[key] == nil {
			first := ""
			for k, v := range c.entries {
				if first == "" || v.at.Before(c.entries[first].at) {
					first = k
				}
			}
			delete(c.entries, first)
		}
		c.entries[key] = fresh
		return fresh, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-work:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.(*exploreCatalog), nil
	}
}

func (s *MediaStore) buildExploreCatalog(ctx context.Context, owner string, q *domain.ExploreQuery, old *exploreCatalog) (*exploreCatalog, error) {
	cat := &exploreCatalog{matches: map[string]exploreMatch{}, members: map[string][]string{}}
	// 原来八个专题仅用作补充样本，既不借用共享相簿也不更改其成员。
	const samples = `SELECT m."assetId"::text,b."albumName" FROM album b
 JOIN album_user u ON u."albumId"=b.id AND u.role='owner' AND u."userId"=$1
 JOIN album_asset m ON m."albumId"=b.id JOIN asset a ON a.id=m."assetId"
 WHERE ` + exploreVisible + ` AND b."deletedAt" IS NULL AND b."customGroupName"='内容主题' AND b.description LIKE '2026-11-22 按画面主题自动归类%本次快照不会自动更新。'`
	rows, err := s.pool.Query(ctx, samples, owner)
	if err != nil {
		return nil, err
	}
	seeds := map[string]uint16{}
	var id, name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		for i, sample := range exploreSamples {
			if name != "" && name == sample {
				seeds[id] |= 1 << i
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(q.Vectors) == 21 {
		var changed []string
		if old != nil {
			rows, err = s.pool.Query(ctx, `SELECT a.id::text,s.xmin::text FROM asset a JOIN smart_search s ON s."assetId"=a.id WHERE `+exploreVisible, owner)
			if err != nil {
				return nil, err
			}
			var revision string
			_, err = pgx.ForEachRow(rows, []any{&id, &revision}, func() error {
				if match, ok := old.matches[id]; ok && match.revision == revision {
					cat.matches[id] = match
				} else {
					changed = append(changed, id)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
		if old == nil || len(changed) > 0 {
			args := []any{owner, changed}
			for _, v := range q.Vectors {
				args = append(args, v)
			}
			rows, err = s.pool.Query(ctx, exploreScores, args...)
			if err != nil {
				return nil, err
			}
			var revision string
			var scores []float32
			_, err = pgx.ForEachRow(rows, []any{&id, &revision, &scores}, func() error {
				cat.matches[id] = exploreMatch{revision: revision, mask: exploreMask(scores)}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	for id := range seeds {
		if _, exists := cat.matches[id]; !exists {
			cat.matches[id] = exploreMatch{}
		}
	}
	for id, match := range cat.matches {
		mask := match.mask | seeds[id]
		// 雪山有自己的入口，从旧山川样本和普通山川中单独分出。
		if mask&(1<<3) != 0 {
			mask &^= 1 << 2
		}
		match.assigned = mask
		cat.matches[id] = match
		for i, name := range exploreNames {
			if mask&(1<<i) != 0 {
				cat.members[name] = append(cat.members[name], id)
			}
		}
	}
	cat.at = time.Now()
	return cat, nil
}

// 详情和人像 ID 共用同一个有序范围。游标以哈希和 UUID 定位，被删除后也能继续。
// nil 代表全库，非 nil 空集合不能退回全库。只有确实属于本专题的封面才能置首。
func (s *MediaStore) explorePageIDs(ctx context.Context, owner string, q *domain.ExploreQuery, ids []string) ([]string, int64, error) {
	const query = `WITH scope AS MATERIALIZED (
 SELECT a.id::text AS id,hashtextextended(a.id::text,$2::bigint) AS h
 FROM asset a WHERE ` + exploreVisible + ` AND ` + explorePeople + ` AND ($3::uuid[] IS NULL OR a.id=ANY($3::uuid[])))
 SELECT count(*), ARRAY(SELECT id FROM scope
 WHERE $4::text='' OR (id<>$5::text AND ($4=$5 OR (h,id)>(hashtextextended($4,$2::bigint),$4)))
 ORDER BY (id=$5::text) DESC,h,id LIMIT $6) FROM scope`
	var limit any = collectionPageSize + 1
	if q.Mode == "ids" {
		limit = nil
	}
	var out []string
	var count int64
	err := s.pool.QueryRow(ctx, query, owner, int64(q.Seed), ids, q.After, q.Anchor, limit).Scan(&count, &out)
	return out, count, err
}

func (s *MediaStore) searchExplore(ctx context.Context, owner string, q *domain.ExploreQuery) (domain.SearchPage, int64, error) {
	var result domain.SearchPage
	if q.Mode == "covers" && q.Theme == "all" {
		return s.exploreCovers(ctx, owner, q.Seed, &exploreCatalog{})
	}
	if q.Mode == "stories" {
		return s.exploreStories(ctx, owner, q)
	}
	if q.Mode == "topics" {
		return s.semanticCovers(ctx, owner, q.Seed)
	}
	var ids []string
	if c, ok := domain.SemanticTopic(q.Theme); ok {
		err := s.pool.QueryRow(ctx, "select coalesce(array_agg(id::text),'{}') from ("+semanticPhotos+") hits", owner, []string{c.ID}, domain.SemanticModel).Scan(&ids)
		if err != nil || len(ids) == 0 {
			return result, 0, err
		}
	} else if q.Theme != "all" {
		catalog, err := s.exploreCatalogFor(ctx, owner, q)
		if err != nil {
			return result, 0, err
		}
		if q.Mode == "covers" {
			return s.exploreCovers(ctx, owner, q.Seed, catalog)
		}
		ids = catalog.members[q.Theme]
		if len(ids) == 0 {
			return result, 0, nil
		}
	}
	ordered, count, err := s.explorePageIDs(ctx, owner, q, ids)
	if err != nil {
		return result, 0, err
	}
	if q.Mode == "ids" {
		result.ExploreIDs = ordered
		return result, count, nil
	}
	if len(ordered) > collectionPageSize {
		ordered = ordered[:collectionPageSize]
		result.HasNext = true
		result.ExploreNext = ordered[len(ordered)-1]
	}
	if len(ordered) > 0 {
		result.Items, err = s.unifiedDetails(ctx, ordered, ordered, domain.SmartSearchRequest{Legacy: domain.MetadataSearch{WithEXIF: true}})
	}
	return result, count, err
}

// 每次只下发一小批轮播封面，总数独立统计；抽取范围包含全部有效图片。
func (s *MediaStore) exploreCovers(ctx context.Context, owner string, seed uint32, catalog *exploreCatalog) (domain.SearchPage, int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text FROM asset a WHERE `+exploreVisible+` AND `+explorePeople+` ORDER BY hashtextextended(a.id::text,$2),a.id`, owner, int64(seed))
	if err != nil {
		return domain.SearchPage{}, 0, err
	}
	defer rows.Close()
	const poolSize = 32
	themes := map[string]domain.ExploreTheme{}
	add := func(name, id string) {
		theme := themes[name]
		theme.Total++
		if len(theme.IDs) < poolSize {
			theme.IDs = append(theme.IDs, id)
		}
		themes[name] = theme
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return domain.SearchPage{}, 0, err
		}
		add("all", id)
		mask := catalog.matches[id].assigned
		for i, name := range exploreNames {
			if mask&(1<<i) != 0 {
				add(name, id)
			}
		}
	}
	return domain.SearchPage{ExploreThemes: themes}, 0, rows.Err()
}

// 封面与详情只读正式命中及本人确认。反馈覆盖自动结果，不扩展到字面或候选。
const semanticPhotos = `SELECT m.term,a.id FROM fork_semantic_match m
 JOIN fork_semantic_recipe r ON r.id=m.term AND r.epoch=m.epoch
 JOIN fork_semantic_state st ON st.asset=m.asset AND st.model=$3
 JOIN asset a ON a.id=m.asset AND st.image=a.checksum
 WHERE ` + exploreVisible + ` AND m.formal AND m.term=ANY($2::text[])
 AND NOT EXISTS (SELECT FROM fork_semantic_feedback f WHERE f.owner=$1 AND f.asset=m.asset AND f.term=m.term)
 UNION ALL SELECT f.term,a.id FROM fork_semantic_feedback f JOIN asset a ON a.id=f.asset
 WHERE ` + exploreVisible + ` AND f.owner=$1 AND f.confirmed AND f.term=ANY($2::text[])`

func (s *MediaStore) semanticCovers(ctx context.Context, owner string, seed uint32) (domain.SearchPage, int64, error) {
	var terms []string
	for _, c := range domain.Concepts {
		if c.Formal < 1 {
			terms = append(terms, c.ID)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT term,count(*),(array_agg(id::text ORDER BY hashtextextended(id::text,$4),id))[1:8] FROM (`+semanticPhotos+`) a WHERE `+explorePeople+` GROUP BY term`, owner, terms, domain.SemanticModel, int64(seed))
	if err != nil {
		return domain.SearchPage{}, 0, err
	}
	defer rows.Close()
	themes := map[string]domain.ExploreTheme{}
	for rows.Next() {
		var id string
		var t domain.ExploreTheme
		if err = rows.Scan(&id, &t.Total, &t.IDs); err != nil {
			return domain.SearchPage{}, 0, err
		}
		key := "semantic:" + id
		if c, ok := domain.SemanticTopic(key); ok {
			t.ZH, t.EN = c.ZH, c.EN
			themes[key] = t
		}
	}
	return domain.SearchPage{ExploreThemes: themes}, 0, rows.Err()
}
