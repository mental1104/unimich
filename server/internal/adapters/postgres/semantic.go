package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

func (s *MediaStore) SemanticPrompts(ctx context.Context, model string, prompts []string) ([]string, error) {
	var out []string
	err := s.pool.QueryRow(ctx, `select array_agg(v.embedding::text order by p.n) from unnest($2::text[]) with ordinality p(prompt,n) join fork_semantic_prompt v on v.prompt=p.prompt and v.model=$1`, model, prompts).Scan(&out)
	if len(out) != len(prompts) {
		return nil, err
	}
	return out, err
}

func (s *MediaStore) SemanticStatus(ctx context.Context, paused *bool) (domain.SemanticProgress, error) {
	var v domain.SemanticProgress
	if paused != nil {
		if _, e := s.pool.Exec(ctx, "update fork_semantic_control set paused=$1,failures=case when $1 then failures else 0 end, updated=now()", *paused); e != nil {
			return v, e
		}
	}
	e := s.pool.QueryRow(ctx, `select paused,failures,retries,(select count(*) from smart_search),(select count(*) from fork_semantic_state where epoch=c.epoch) from fork_semantic_control c`).Scan(&v.Paused, &v.Failures, &v.Retries, &v.Total, &v.Completed)
	return v, e
}

func (s *MediaStore) SemanticFeedback(ctx context.Context, owner, id, term string, value *bool, elevated bool) (bool, error) {
	sql := `with allowed as (select id from asset where id=$1 and "ownerId"=$2 and "deletedAt" is null and visibility<>'hidden' and (visibility!='locked' or $4) for share) `
	args := []any{id, owner, term, elevated}
	if value == nil {
		sql += `delete from fork_semantic_feedback where asset in (select id from allowed) and owner=$2 and term=$3`
	} else {
		sql += `insert into fork_semantic_feedback(asset,owner,term,confirmed) select id,$2,$3,$5 from allowed on conflict(owner,term,asset) do update set confirmed=excluded.confirmed,updated=now()`
		args = append(args, *value)
	}
	tag, e := s.pool.Exec(ctx, sql, args...)
	return tag.RowsAffected() > 0, e
}

// 每个词内部合并字面与正式标签，不同词取交集。候选单独查询，反馈只对当前账号生效。
func (s *MediaStore) SemanticIDs(ctx context.Context, user string, elevated bool, q domain.SmartSearchRequest, after string, offset, limit int64, latest bool) ([]string, error) {
	b, e := s.unifiedBase(ctx, user, elevated, q)
	if e != nil {
		return nil, e
	}
	if q.Query == nil || limit < 1 || limit > 1100001 || offset < 0 {
		return nil, errors.New("invalid semantic page")
	}
	terms := domain.SemanticTerms(*q.Query)
	if len(terms) == 0 {
		return nil, nil
	}
	for _, term := range terms {
		var routes []string
		c := term.Concept
		if !q.Candidates || c.ID == "" {
			paths, e := s.unifiedRoutes(ctx, term.Text)
			if e != nil {
				return nil, e
			}
			for _, r := range paths {
				if r.speech {
					// 先按正文索引取候选，防止分页排序让短词逐行重新分词。限制仅在外层授权后应用。
					routes = append(routes, `(with hits as materialized (select vt."assetId",vt."transcriptId" from fork_video_transcript_search vt where `+r.predicate(&b)+`) select h."assetId" from hits h join fork_video_transcript_current cur using ("assetId","transcriptId"))`)
				} else {
					routes = append(routes, "select "+r.id+" from "+r.table+" where "+r.predicate(&b))
				}
			}
			place := `(coalesce(city,'')||' '||coalesce(state,'')||' '||coalesce(country,''))`
			loc := (unifiedRoute{column: place, term: paths[0].term, short: paths[0].short}).predicate(&b)
			routes = append(routes, `select "assetId" from asset_exif where `+loc)
			tag := b.lexicalContains("t.value", term.Text)
			if c.ID != "" {
				tag = "(" + tag + ` or lower(t.value)=any(` + b.bind(strings.Split(strings.ToLower(c.ZH+","+c.EN+","+c.Aliases), ",")) + "::text[]))"
			}
			routes = append(routes, `select ta."assetId" from tag_asset ta join tag t on t.id=ta."tagId" where t."userId"=`+b.bind(user)+" and "+tag)
		}
		if c.ID != "" {
			key := b.bind(c.ID)
			owner := b.bind(user)
			feedback := `select asset from fork_semantic_feedback where owner=` + owner + " and term=" + key
			auto := `select m.asset from fork_semantic_match m join fork_semantic_recipe r on r.id=m.term and r.epoch=m.epoch join fork_semantic_state st on st.asset=m.asset join asset a on a.id=m.asset and st.image=a.checksum where m.term=` + key + ` and m.formal=` + b.bind(!q.Candidates) + ` and st.model=` + b.bind(domain.SemanticModel) + ` and m.asset not in (` + feedback + ")"
			routes = append(routes, auto)
			if !q.Candidates {
				routes = append(routes, feedback+" and confirmed")
			}
		}
		b.conditions = append(b.conditions, "asset.id in ("+strings.Join(routes, " union all ")+")")
	}
	if after != "" {
		b.conditions = append(b.conditions, "asset.id>"+b.bind(after)+"::uuid")
	}
	order := "asset.id"
	if latest {
		order = `asset."fileCreatedAt" desc,asset.id desc`
	}
	sql := `select asset.id::text from asset left join asset_exif on asset_exif."assetId"=asset.id where ` + strings.Join(b.conditions, " AND ") + " order by " + order + " limit " + b.bind(limit) + " offset " + b.bind(offset)
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `set local jit=off;set local statement_timeout='15s';set local max_parallel_workers_per_gather=0`); e != nil {
		return nil, e
	}
	rows, e := tx.Query(ctx, sql, b.args...)
	if e != nil {
		return nil, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	return ids, tx.Commit(ctx)
}
