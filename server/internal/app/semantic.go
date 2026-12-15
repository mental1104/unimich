package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"log/slog"
	"math"
	"net/http"
	"time"
)

// 只消费受控词表和固定专题。一次仅补一个缺失的提示，暂停和故障都保留进度。
func semanticPrompt(ctx context.Context, pool *pgxpool.Pool, urls []string) (bool, error) {
	prompts := append([]string{}, application.ExplorePrompts...)
	for _, c := range domain.Concepts {
		prompts = append(prompts, c.Prompt)
		if c.Negative != "" {
			prompts = append(prompts, c.Negative)
		}
	}
	var prompt string
	err := pool.QueryRow(ctx, `select p from unnest($1::text[]) p where not exists(select from fork_semantic_prompt where model=$2 and prompt=p) limit 1`, prompts, domain.SemanticModel).Scan(&prompt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	enc := machinelearning.NewTextEncoder(ctx, http.DefaultClient)
	defer enc.Close()
	if err = enc.Configure(domain.MachineLearningEndpoints{Enabled: true, URLs: urls}); err != nil {
		return false, err
	}
	lang := "en"
	value, err := enc.EncodeText(ctx, domain.TextEncodingRequest{ModelName: domain.SemanticModel, Query: prompt, Language: &lang})
	if err != nil {
		return false, err
	}
	_, err = pool.Exec(ctx, `insert into fork_semantic_prompt values($1,$2,$3::vector) on conflict do nothing`, domain.SemanticModel, prompt, value)
	return true, err
}

type semanticRule struct {
	domain.Concept
	epoch              int
	positive, negative []float32
	support            *semanticRule
}

func unit(a []float32) ([]float32, error) {
	var d float64
	for _, v := range a {
		d += float64(v) * float64(v)
	}
	if len(a) != 768 || !(d > 0) {
		return nil, errors.New("invalid semantic vector")
	}
	n := float32(math.Sqrt(d))
	for i := range a {
		a[i] /= n
	}
	return a, nil
}
func dot(a, b []float32) float64 {
	var s float32
	for i, x := range a {
		s += x * b[i]
	}
	return float64(s)
}
func (r semanticRule) score(v []float32) float64 {
	s := dot(r.positive, v)
	if len(r.negative) > 0 {
		s -= math.Max(0, dot(r.negative, v)-s+0.005)
	}
	return s
}

// 额外证据只约束正式匹配，弱证据仍可在候选中查看。修改条件需递增对应配方版本。
func (r semanticRule) accepts(v []float32, captured time.Time, zone string) bool {
	switch r.ID {
	case "dog":
		return r.support != nil && r.support.score(v) < -0.043
	case "golden_sunlit_snow_peaks":
		return r.support != nil && r.support.score(v) >= 0.094
	case "starry_sky":
		return r.support != nil && r.support.score(v) >= 0.06
	case "sunset":
		loc := domain.CaptureTimeLocation(zone)
		if loc == nil || captured.IsZero() {
			return false
		}
		hour := captured.In(loc).Hour()
		return hour >= 16 && hour <= 21
	}
	return true
}

func loadRules(ctx context.Context, p *pgxpool.Pool) ([]semanticRule, error) {
	rows, e := p.Query(ctx, `select prompt,embedding::real[] from fork_semantic_prompt where model=$1`, domain.SemanticModel)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	vectors := map[string][]float32{}
	for rows.Next() {
		var key string
		var v []float32
		if e = rows.Scan(&key, &v); e != nil {
			return nil, e
		}
		vectors[key], e = unit(v)
		if e != nil {
			return nil, e
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	var rules []semanticRule
	for _, c := range domain.Concepts {
		if vectors[c.Prompt] == nil || c.Negative != "" && vectors[c.Negative] == nil {
			return nil, errors.New("missing semantic prompt")
		}
		rules = append(rules, semanticRule{Concept: c, positive: vectors[c.Prompt], negative: vectors[c.Negative]})
	}
	// 辅助词仅提供向量，不依赖该词是否命中、发布次序或上次结果。
	byID := map[string]*semanticRule{}
	for i := range rules {
		byID[rules[i].ID] = &rules[i]
	}
	for id, aux := range map[string]string{"dog": "document", "golden_sunlit_snow_peaks": "snow_covered_mountains", "starry_sky": "milky_way"} {
		if r := byID[id]; r != nil {
			r.support = byID[aux]
			if r.support == nil {
				return nil, fmt.Errorf("missing semantic support %s", aux)
			}
		}
	}
	return rules, nil
}

// 配方代际只由识别字段决定，翻译和别名不会使任何资产失效。
func signature(c domain.Concept) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q %q %q %g %g %d", c.Prompt, c.Negative, c.Source, c.Formal, c.Candidate, c.Version))))
}
func publishRules(ctx context.Context, p *pgxpool.Pool, rules []semanticRule) (int, error) {
	tx, e := p.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	var epoch int
	if e = tx.QueryRow(ctx, "select epoch from fork_semantic_control for update").Scan(&epoch); e != nil {
		return 0, e
	}
	rows, e := tx.Query(ctx, "select id,signature,epoch from fork_semantic_recipe")
	if e != nil {
		return 0, e
	}
	type revision struct {
		sig   string
		epoch int
	}
	old := map[string]revision{}
	for rows.Next() {
		var k string
		var v revision
		if e = rows.Scan(&k, &v.sig, &v.epoch); e != nil {
			return 0, e
		}
		old[k] = v
	}
	if e = rows.Err(); e != nil {
		return 0, e
	}
	changed := false
	for i, r := range rules {
		v := old[r.ID]
		delete(old, r.ID)
		sig := signature(r.Concept)
		if r.support != nil {
			sig += fmt.Sprintf(" %q %q", r.support.Prompt, r.support.Negative)
		}
		rules[i].epoch = v.epoch
		if sig == v.sig {
			continue
		}
		changed = true
		rules[i].epoch = epoch + 1
		if _, e = tx.Exec(ctx, `insert into fork_semantic_recipe values($1,$2,$3,$4) on conflict(id) do update set signature=excluded.signature,epoch=excluded.epoch,version=excluded.version`, r.ID, sig, epoch+1, r.Version); e != nil {
			return 0, e
		}
	}
	for id := range old {
		if _, e = tx.Exec(ctx, "delete from fork_semantic_recipe where id=$1", id); e != nil {
			return 0, e
		}
	}
	if changed {
		epoch++
		if _, e = tx.Exec(ctx, "update fork_semantic_control set epoch=$1,updated=now()", epoch); e != nil {
			return 0, e
		}
	}
	return epoch, tx.Commit(ctx)
}

type semanticScan struct {
	rules []semanticRule
	epoch int
	after string
}

func (s *semanticScan) batch(ctx context.Context, p *pgxpool.Pool) (int, error) {
	tx, e := p.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `set local jit=off;set local enable_mergejoin=off;set local enable_hashjoin=off;set local work_mem='4MB';set local max_parallel_workers_per_gather=0;set local lock_timeout='1s';set local statement_timeout='12s'`); e != nil {
		return 0, e
	}
	// 行锁使向量更新和过期触发器与本批提交串行，掉线时整批回滚。
	rows, e := tx.Query(ctx, `with todo as materialized (select v."assetId",coalesce(st.epoch,0) as prev from smart_search v left join fork_semantic_state st on st.asset=v."assetId" where v."assetId">coalesce(nullif($1,'')::uuid,'00000000-0000-0000-0000-000000000000') and (st.epoch is null or st.epoch<$2) order by v."assetId" limit 256 for share of v) select v."assetId"::text,a.checksum,md5(vector_send(v.embedding)),v.embedding::real[],todo.prev,
 a."originalFileName" ~* '^(screenshot|屏幕快照|截屏)',coalesce(x."fNumber"::text,''),coalesce(x."exposureTime",''),a."fileCreatedAt",coalesce(x."timeZone",'')
 from todo join smart_search v using("assetId") join asset a on a.id=v."assetId"
 left join asset_exif x on x."assetId"=a.id
 order by v."assetId"`, s.after, s.epoch)
	if e != nil {
		return 0, e
	}
	defer rows.Close()
	hashes := []string{}
	images := [][]byte{}
	matches := [][]any{}
	ids := []string{}
	previous := []int32{}
	for rows.Next() {
		var id, hash, ap, sh, zone string
		var captured time.Time
		var checksum []byte
		var v []float32
		var prev int
		var screen bool
		if e = rows.Scan(&id, &checksum, &hash, &v, &prev, &screen, &ap, &sh, &captured, &zone); e != nil {
			return 0, e
		}
		if _, e = unit(v); e != nil {
			return 0, e
		}
		photo := domain.HasCaptureExposure(ap, sh)
		ids = append(ids, id)
		previous = append(previous, int32(prev))
		images = append(images, checksum)
		hashes = append(hashes, hash)
		for _, r := range s.rules {
			if r.epoch <= prev {
				continue
			}
			score := r.score(v)
			source := "clip"
			formal := r.Formal < 1 && score >= r.Formal && photo && r.accepts(v, captured, zone)
			if r.ID == "screenshot" {
				formal = !photo && score >= r.Formal
				if screen && !photo {
					score = 1
					formal = true
					source = "filename"
				}
			}
			if score >= r.Candidate {
				matches = append(matches, []any{id, r.ID, float32(score), formal, r.epoch, source})
			}
		}
	}
	if e = rows.Err(); e != nil {
		return 0, e
	}
	if len(ids) == 0 {
		s.after = ""
		return 0, nil
	}
	if _, e = tx.Exec(ctx, `delete from fork_semantic_match m using unnest($1::uuid[],$2::int[]) a(id,prev),fork_semantic_recipe r where m.asset=a.id and m.term=r.id and r.epoch>a.prev`, ids, previous); e != nil {
		return 0, e
	}
	if _, e = tx.Exec(ctx, `insert into fork_semantic_state select id,image,vec,$4,$5 from unnest($1::uuid[],$2::bytea[],$3::text[]) a(id,image,vec) on conflict(asset) do update set epoch=excluded.epoch`, ids, images, hashes, s.epoch, domain.SemanticModel); e != nil {
		return 0, e
	}
	if len(matches) > 0 {
		if _, e = tx.CopyFrom(ctx, pgx.Identifier{"fork_semantic_match"}, []string{"asset", "term", "score", "formal", "epoch", "source"}, pgx.CopyFromRows(matches)); e != nil {
			return 0, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return 0, e
	}
	s.after = ids[len(ids)-1]
	return len(ids), nil
}

// 共享现有 Worker 生命周期。单批串行，按实际耗时让出至少三倍时间；故障连续五次暂停，管理员恢复。
func runSemantic(ctx context.Context, p *pgxpool.Pool, info *application.ServerInfo) error {
	var scan semanticScan
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		start := time.Now()
		active, err := scan.tick(ctx, p, info)
		delay = time.Minute
		if err != nil && ctx.Err() == nil {
			slog.Warn("Semantic batch deferred", "error", err)
			_, _ = p.Exec(ctx, `update fork_semantic_control set failures=failures+1,retries=retries+1,paused=paused or failures>=4,updated=now()`)
		} else if active {
			delay = max(150*time.Millisecond, 3*time.Since(start))
		}
	}
}

func (s *semanticScan) tick(ctx context.Context, p *pgxpool.Pool, info *application.ServerInfo) (bool, error) {
	var installed bool
	if e := p.QueryRow(ctx, "select to_regclass('fork_semantic_control') is not null").Scan(&installed); e != nil || !installed {
		return false, e
	}
	var paused bool
	var failures int
	if e := p.QueryRow(ctx, `select paused,failures from fork_semantic_control`).Scan(&paused, &failures); e != nil || paused {
		return false, e
	}
	urls, e := info.SemanticEndpoints(ctx)
	if e != nil || len(urls) == 0 {
		return false, e
	}
	if s.rules == nil {
		if more, e := semanticPrompt(ctx, p, urls); more || e != nil {
			return more, e
		}
		rules, e := loadRules(ctx, p)
		if e != nil {
			return false, e
		}
		epoch, e := publishRules(ctx, p, rules)
		if e != nil {
			return false, e
		}
		s.rules = rules
		s.epoch = epoch
	}
	n, e := s.batch(ctx, p)
	if e == nil && (n > 0 || failures > 0) {
		_, e = p.Exec(ctx, "update fork_semantic_control set failures=0,updated=now()")
	}
	return n > 0, e
}
