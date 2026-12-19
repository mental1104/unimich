package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

type discoveryResult struct {
	report domain.TagDiscovery
	err    error
}
type discoveryRequest struct {
	ctx   context.Context
	owner string
	reply chan discoveryResult
}

// 与富化规则共用生命周期。按需串行执行，页面关闭或服务停止时中止，不持久化样片权限。
func (s *MediaStore) discoveryLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.discovery:
			run, cancel := context.WithCancel(job.ctx)
			stop := context.AfterFunc(ctx, cancel)
			report, e := s.mineTags(run, job.owner)
			stop()
			cancel()
			job.reply <- discoveryResult{report, e}
		}
	}
}

func (s *MediaStore) DiscoverTags(ctx context.Context, owner string) (domain.TagDiscovery, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	job := discoveryRequest{ctx, owner, make(chan discoveryResult, 1)}
	select {
	case s.discovery <- job:
	default:
		return domain.TagDiscovery{}, errors.New("discovery unavailable")
	}
	select {
	case <-ctx.Done():
		return domain.TagDiscovery{}, ctx.Err()
	case res := <-job.reply:
		return res.report, res.err
	}
}

const visualInput = `
WITH picked AS MATERIALIZED (
 SELECT a.id,a."fileCreatedAt"::date AS day
 FROM fork_semantic_state st JOIN asset a ON a.id=st.asset AND st.image=a.checksum
 WHERE st.model=$2 AND a."ownerId"=$1 AND a.visibility='timeline' AND a."deletedAt" IS NULL AND a.type='IMAGE'
 ORDER BY st.asset LIMIT 8192)
SELECT p.id::text,p.day::text,v.embedding::real[],terms.ids
 FROM picked p JOIN smart_search v ON v."assetId"=p.id
 CROSS JOIN LATERAL (
 SELECT ARRAY(SELECT m.term FROM fork_semantic_match m JOIN fork_semantic_recipe r ON r.id=m.term AND r.epoch=m.epoch
 WHERE m.asset=p.id AND m.source='clip' AND NOT EXISTS(
 SELECT FROM fork_semantic_feedback f WHERE f.owner=$1 AND f.asset=p.id AND f.term=m.term)
 ORDER BY m.score DESC,m.term LIMIT 5) ids) terms
 WHERE cardinality(terms.ids)>=2 ORDER BY p.id`

func (s *MediaStore) mineTags(ctx context.Context, owner string) (domain.TagDiscovery, error) {
	out := domain.TagDiscovery{DAGNode: "enrichment.discovery", Model: domain.SemanticModel, Candidates: []domain.DiscoveredTag{}}
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if e != nil {
		return out, e
	}
	defer tx.Rollback(context.Background())
	if _, e = tx.Exec(ctx, "SET LOCAL jit=off"); e != nil {
		return out, e
	}
	rows, e := tx.Query(ctx, visualInput, owner, domain.SemanticModel)
	if e != nil {
		return out, e
	}
	var samples []visualSample
	for rows.Next() {
		var a visualSample
		if e = rows.Scan(&a.id, &a.day, &a.vector, &a.terms); e != nil {
			rows.Close()
			return out, e
		}
		if len(a.vector) == 768 {
			samples = append(samples, a)
		}
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	out.Scanned = len(samples)
	candidates := mineVisual(samples)
	if len(candidates) == 0 {
		return out, nil
	}
	// 统一在候选样片和对照样片上比较，避免把覆盖广泛的相簿误作同类。
	ids := map[string]bool{}
	for _, c := range candidates {
		for _, id := range c.Samples {
			ids[id] = true
		}
	}
	for _, s := range samples[:min(len(samples), 128)] {
		ids[s.id] = true
	}
	var scope []string
	for id := range ids {
		scope = append(scope, id)
	}
	rows, e = tx.Query(ctx, `SELECT value,NULL::jsonb,ARRAY(SELECT ta."assetId"::text FROM tag_closure cl JOIN tag_asset ta ON ta."tagId"=cl.id_descendant WHERE cl.id_ancestor=t.id AND ta."assetId"=ANY($2::uuid[])) FROM tag t WHERE t."userId"=$1
 UNION ALL SELECT name,conditions::jsonb,'{}'::text[] FROM fork_search_preset WHERE "userId"=$1`, owner, scope)
	if e != nil {
		return out, e
	}
	names := map[string]bool{}
	var sets []map[string]bool
	add := func(ids []string) {
		if len(ids) == 0 {
			return
		}
		set := map[string]bool{}
		for _, id := range ids {
			set[id] = true
		}
		sets = append(sets, set)
	}
	batch := &pgx.Batch{}
	for rows.Next() {
		var name string
		var raw []byte
		var linked []string
		if e = rows.Scan(&name, &raw, &linked); e != nil {
			rows.Close()
			return out, e
		}
		names[discoveryKey(name)] = true
		names[discoveryKey(name[strings.LastIndex(name, "/")+1:])] = true
		if raw == nil {
			add(linked)
			continue
		}
		b, err := s.enrichmentFilter(owner, raw)
		if err != nil {
			out.Unchecked++
			continue
		}
		arg := b.bind(scope)
		batch.Queue(`SELECT ARRAY(SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE asset.id=ANY(`+arg+`::uuid[]) AND `+strings.Join(b.conditions, " AND ")+")", b.args...).QueryRow(func(row pgx.Row) error {
			var matched []string
			if err := row.Scan(&matched); err != nil {
				return err
			}
			add(matched)
			return nil
		})
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if batch.Len() > 0 {
		if e = tx.SendBatch(ctx, batch).Close(); e != nil {
			return out, e
		}
	}
	for _, c := range candidates {
		if seenDiscovery(c, names, sets) {
			out.Duplicates++
			continue
		}
		out.Candidates = append(out.Candidates, c)
		add(c.Samples)
	}
	return out, nil
}
