package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// 与智能相簿共用条件编译器，额外限制为账号自己的时间线，且必须完成元数据提取。
const enrichmentInput = ` FROM asset JOIN asset_job_status j ON j."assetId"=asset.id
 LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id `
const enrichmentVisible = `asset."ownerId"=$1 AND asset.visibility='timeline' AND asset."deletedAt" IS NULL AND j."metadataExtractedAt" IS NOT NULL`

func (s *MediaStore) enrichmentFilter(owner string, raw []byte) (searchSQL, error) {
	q, e := s.smartFilter(raw)
	if e != nil {
		return searchSQL{}, e
	}
	return structuredSearchConditions(owner, q)
}

func (s *MediaStore) PreviewTagRule(ctx context.Context, owner string, d domain.TagRuleDraft, save bool) (domain.TagRulePreview, error) {
	var v domain.TagRulePreview
	raw := d.Conditions
	if d.AutoTag {
		if d.History {
			return v, &domain.Fault{Kind: domain.Invalid, Message: "Automatic tagging requires new assets"}
		}
		var err error
		raw, err = json.Marshal(autoFilter{Auto: true, Exclusive: d.Exclusive, Filter: d.Conditions})
		if err != nil {
			return v, err
		}
	}
	b, e := s.enrichmentFilter(owner, d.Conditions)
	if e != nil {
		return v, e
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return v, e
	}
	defer tx.Rollback(ctx)
	tag := b.bind(d.TagID)
	// 摘要覆盖目标、条件、回溯范围及实际命中集合。新增素材或预览条件变化时重新确认。
	e = tx.QueryRow(ctx, `WITH hits AS MATERIALIZED (
 SELECT asset.id,asset."fileCreatedAt" taken,EXISTS(SELECT FROM tag_asset ta WHERE ta."assetId"=asset.id AND ta."tagId"=`+tag+`::uuid) existing`+enrichmentInput+`
 WHERE `+enrichmentVisible+` AND `+strings.Join(b.conditions, " AND ")+`)
 SELECT count(*),count(*) FILTER(WHERE existing),
 ARRAY(SELECT id::text FROM hits ORDER BY taken DESC,id LIMIT 12),
 encode(sha256(convert_to(concat_ws('|',$1::uuid,`+tag+`::uuid,`+b.bind(raw)+`::jsonb,`+b.bind(d.History)+`::boolean,
 string_agg(id::text,',' ORDER BY id)),'UTF8')),'hex') FROM hits`, b.args...).Scan(&v.Count, &v.Existing, &v.Samples, &v.Revision)
	if e != nil || !save {
		return v, e
	}
	if d.Preview != v.Revision {
		return v, &domain.Fault{Kind: domain.Conflict, Message: "Preview changed"}
	}
	result, e := tx.Exec(ctx, `INSERT INTO fork_tag_rule(owner,tag,name,conditions,history,created)
 SELECT $1,id,$3,$4,$5,clock_timestamp() FROM tag WHERE id=$2 AND "userId"=$1 ON CONFLICT DO NOTHING`, owner, d.TagID, d.Name, raw, d.History)
	if e != nil {
		return v, e
	}
	if result.RowsAffected() != 1 {
		return v, &domain.Fault{Kind: domain.Conflict, Message: "Rule name or target changed"}
	}
	return v, tx.Commit(ctx)
}

func (s *MediaStore) ListTagRules(ctx context.Context, owner string) ([]domain.TagRule, error) {
	rows, e := s.pool.Query(ctx, `SELECT r.id::text,r.name,r.tag::text,coalesce(r.conditions->'filter',r.conditions),r.created,
 coalesce(r.conditions->>'autoTag'='true',false),coalesce(r.conditions->>'exclusive'='true',false),r.history,r.enabled,r.checked,r.failures,
 (SELECT count(*) FROM fork_tag_match m JOIN tag_asset ta ON ta."tagId"=r.tag AND ta."assetId"=m.asset JOIN asset ON asset.id=m.asset JOIN asset_job_status j ON j."assetId"=asset.id WHERE m.rule=r.id AND `+enrichmentVisible+`),
 (SELECT count(*) FROM fork_tag_match m JOIN asset ON asset.id=m.asset JOIN asset_job_status j ON j."assetId"=asset.id
 WHERE m.rule=r.id AND `+enrichmentVisible+`) FROM fork_tag_rule r WHERE r.owner=$1 ORDER BY r.created DESC,r.id`, owner)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []domain.TagRule{}
	for rows.Next() {
		var v domain.TagRule
		if e = rows.Scan(&v.ID, &v.Name, &v.TagID, &v.Conditions, &v.Created, &v.AutoTag, &v.Exclusive, &v.History, &v.Enabled, &v.Checked, &v.Failures, &v.Tagged, &v.Matches); e != nil {
			return nil, e
		}
		// 已手动移除或互斥冲突的命中仍可复核。
		if v.Matches > 0 {
			v.DAGNode = "enrichment"
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *MediaStore) TagRuleResults(ctx context.Context, owner, id, after string, pending bool) ([]string, error) {
	rows, e := s.pool.Query(ctx, `SELECT asset.id::text FROM fork_tag_match m JOIN fork_tag_rule r ON r.id=m.rule
 JOIN asset ON asset.id=m.asset JOIN asset_job_status j ON j."assetId"=asset.id
 WHERE r.owner=$1 AND r.id=$2 AND (NOT $4::boolean OR NOT EXISTS(SELECT 1 FROM tag_asset ta WHERE ta."tagId"=r.tag AND ta."assetId"=asset.id)) AND ($3::text='' OR asset.id>NULLIF($3::text,'')::uuid) AND `+enrichmentVisible+` ORDER BY asset.id LIMIT 60`, owner, id, after, pending)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
func (s *MediaStore) ChangeTagRule(ctx context.Context, owner, id, cmd string) error {
	sql := map[string]string{
		"pause":  "UPDATE fork_tag_rule SET enabled=false",
		"resume": "UPDATE fork_tag_rule SET enabled=true,due=now(),failures=0",
		"retry":  "UPDATE fork_tag_rule SET enabled=true,due=now(),failures=0,sweep=NULL",
		"delete": "DELETE FROM fork_tag_rule",
	}[cmd]
	if sql == "" {
		return ports.ErrNotFound
	}
	r, e := s.pool.Exec(ctx, sql+" WHERE owner=$1 AND id=$2", owner, id)
	if e == nil && r.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return e
}

func (s *MediaStore) TagRuleProgress(ctx context.Context) (domain.TagRuleProgress, error) {
	var v domain.TagRuleProgress
	e := s.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE enabled),count(*) FILTER(WHERE enabled AND failures>=3),
 count(*) FILTER(WHERE enabled AND failures<3 AND due<=now()),max(checked) FROM fork_tag_rule`).Scan(&v.Total, &v.Enabled, &v.Failed, &v.Due, &v.Last)
	return v, e
}

// 与人物图谱相同的后台运行方式。无规则时只看小表，不扫描图库。
func (s *MediaStore) StartTagEnrichment(ctx context.Context) {
	s.discovery = make(chan discoveryRequest, 2)
	go s.discoveryLoop(ctx)
	go func() {
		delay := time.Second
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			ran, e := s.enrichNext(ctx)
			delay = 10 * time.Second
			if ran {
				delay = time.Second
			}
			if e != nil && ctx.Err() == nil {
				delay = 30 * time.Second
				slog.Warn("Tag enrichment deferred")
			}
		}
	}()
}

func (s *MediaStore) enrichNext(ctx context.Context) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	var ready bool
	if e = tx.QueryRow(ctx, "SELECT to_regclass('public.fork_tag_rule') IS NOT NULL").Scan(&ready); e != nil || !ready {
		return false, e
	}
	var id, owner string
	var raw []byte
	e = tx.QueryRow(ctx, `SELECT id::text,owner::text,conditions FROM fork_tag_rule
 WHERE enabled AND failures<3 AND due<=now() ORDER BY due,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &owner, &raw)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	// 子事务失败只写重试状态，不移动上次成功水位。暂停、删除与相同规则的执行串行。
	sub, e := tx.Begin(ctx)
	if e != nil {
		return true, e
	}
	var mode autoFilter
	if e = json.Unmarshal(raw, &mode); e == nil {
		if mode.Auto {
			e = s.applyAutoTags(ctx, sub, owner, &id)
		} else {
			e = s.enrichBatch(ctx, sub, id, owner, raw)
		}
	}
	if e != nil {
		if rollback := sub.Rollback(ctx); rollback != nil {
			return true, rollback
		}
		if _, fail := tx.Exec(ctx, `UPDATE fork_tag_rule SET failures=failures+1,due=now()+interval '1 minute'*(failures+1) WHERE id=$1`, id); fail != nil {
			return true, fail
		}
	} else if e = sub.Commit(ctx); e != nil {
		return true, e
	}
	if commit := tx.Commit(ctx); commit != nil {
		return true, commit
	}
	return true, e
}

func (s *MediaStore) enrichBatch(ctx context.Context, tx pgx.Tx, id, owner string, raw []byte) error {
	b, e := s.enrichmentFilter(owner, raw)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); e != nil {
		return e
	}
	// 重叠窗口覆盖正常并发提交；每日在原范围内核对迟到、漏记或被撤回的匹配。
	rule := b.bind(id)
	_, e = tx.Exec(ctx, `WITH config AS (SELECT *,sweep IS NULL OR sweep<now()-interval '1 day' AS full_scan FROM fork_tag_rule WHERE id=`+rule+`),
 changed AS MATERIALIZED (
 SELECT asset.id,coalesce((`+enrichmentVisible+` AND `+strings.Join(b.conditions, " AND ")+`),false) AS hit
 FROM asset LEFT JOIN asset_job_status j ON j."assetId"=asset.id LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id CROSS JOIN config c
 WHERE asset."ownerId"=$1 AND (c.history OR asset."createdAt">=c.created)
 AND (c.full_scan OR greatest(asset."updatedAt",asset_exif."updatedAt",j."metadataExtractedAt")>=c.checked-interval '30 seconds')),
 removed AS (DELETE FROM fork_tag_match m USING changed x WHERE m.rule=`+rule+` AND m.asset=x.id AND NOT x.hit),
 added AS (INSERT INTO fork_tag_match(rule,asset) SELECT `+rule+`,id FROM changed WHERE hit ON CONFLICT DO NOTHING)
 UPDATE fork_tag_rule SET failures=0,checked=now(),due=now()+interval '2 minutes',
 sweep=CASE WHEN config.full_scan THEN now() ELSE config.sweep END FROM config WHERE fork_tag_rule.id=config.id`, b.args...)
	return e
}
