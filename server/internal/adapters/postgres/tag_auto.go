package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// 单独封装正式模式，旧的观察规则继续使用原始条件。默认不写标签。
type autoFilter struct {
	Auto      bool            `json:"autoTag"`
	Exclusive bool            `json:"exclusive"`
	Filter    json.RawMessage `json:"filter"`
}
type autoRule struct {
	ID      string
	Filter  []byte
	Created time.Time
}

// 同账号只取一次增量。以入库时间划界，晚到的元数据和定位修订从增量水位补齐。
// 仅当有候选资产时才编译规则。整批事务成功后推进水位，失败时保留原水位。
func (s *MediaStore) applyAutoTags(ctx context.Context, tx pgx.Tx, owner string, failed *string) error {
	var acquired bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1, 1937))", owner).Scan(&acquired); err != nil || !acquired {
		return err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text,r.conditions->'filter',r.created FROM fork_tag_rule r JOIN tag t ON t.id=r.tag AND t."userId"=r.owner
 WHERE r.owner=$1 AND r.enabled AND NOT r.history AND r.conditions->>'autoTag'='true'
 AND (r.failures=0 OR (r.failures<3 AND r.due<=now())) ORDER BY r.id FOR UPDATE OF r`, owner)
	if err != nil {
		return err
	}
	rules, err := pgx.CollectRows(rows, pgx.RowToStructByPos[autoRule])
	if err != nil || len(rules) == 0 {
		return err
	}
	keys := make([]string, len(rules))
	for i, r := range rules {
		keys[i] = r.ID
	}
	rows, err = tx.Query(ctx, `WITH bounds AS (
 SELECT min(created) cutoff,min(CASE WHEN sweep IS NULL OR sweep<now()-interval '1 day' THEN '-infinity'::timestamptz ELSE checked-interval '30 seconds' END) since
 FROM fork_tag_rule WHERE id=ANY($2::uuid[]))
 SELECT asset.id::text`+enrichmentInput+` CROSS JOIN bounds
 WHERE `+enrichmentVisible+` AND asset.type IN ('IMAGE','VIDEO') AND asset."createdAt">=bounds.cutoff
 AND greatest(asset."createdAt",asset."updatedAt",asset_exif."updatedAt",j."metadataExtractedAt")>=bounds.since`, owner, keys)
	if err != nil {
		return err
	}
	assets, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for len(assets) > 0 {
		n := min(256, len(assets))
		if err = s.matchAutoTags(ctx, tx, owner, rules, assets[:n], failed); err != nil {
			return err
		}
		assets = assets[n:]
	}
	_, err = tx.Exec(ctx, `UPDATE fork_tag_rule SET failures=0, checked=now(), due=now()+interval '30 seconds',
 sweep=CASE WHEN sweep IS NULL OR sweep<now()-interval '1 day' THEN now() ELSE sweep END WHERE id=ANY($1::uuid[])`, keys)
	return err
}

func (s *MediaStore) matchAutoTags(ctx context.Context, tx pgx.Tx, owner string, rules []autoRule, assets []string, failed *string) error {
	batch := &pgx.Batch{}
	for _, r := range rules {
		b, err := s.enrichmentFilter(owner, r.Filter)
		if err != nil {
			*failed = r.ID
			return err
		}
		query := `SELECT asset.id::text` + enrichmentInput + ` WHERE asset.id=ANY(` + b.bind(assets) + `::uuid[]) AND asset."createdAt">=` + b.bind(r.Created) + ` AND ` + enrichmentVisible + ` AND ` + strings.Join(b.conditions, " AND ")
		batch.Queue(query, b.args...)
	}
	result := tx.SendBatch(ctx, batch)
	defer result.Close()
	var matched, targets []string
	for _, r := range rules {
		rows, err := result.Query()
		if err != nil {
			*failed = r.ID
			return err
		}
		hits, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			*failed = r.ID
			return err
		}
		for _, id := range hits {
			matched = append(matched, id)
			targets = append(targets, r.ID)
		}
	}
	if err := result.Close(); err != nil {
		return err
	}
	if len(matched) == 0 {
		return nil
	}
	// 命中记录同时作为已处理凭据。手动移除或互斥冲突不自动补写，旧的人工关联不改来源。
	_, err := tx.Exec(ctx, `WITH hits AS MATERIALIZED (
 SELECT x.asset,r.id AS rule,r.tag,r.conditions->>'exclusive'='true' AS exclusive_hit
 FROM unnest($2::uuid[],$3::uuid[]) x(asset,rule)
 JOIN fork_tag_rule r ON r.id=x.rule AND r.owner=$1 AND r.enabled AND NOT r.history
 JOIN tag t ON t.id=r.tag AND t."userId"=r.owner
 JOIN asset ON asset.id=x.asset AND asset."createdAt">=r.created
 JOIN asset_job_status j ON j."assetId"=asset.id WHERE `+enrichmentVisible+`),
 conflicts AS (SELECT asset FROM hits WHERE exclusive_hit GROUP BY asset HAVING count(DISTINCT tag)>1),
 fresh AS (INSERT INTO fork_tag_match(rule,asset) SELECT rule,asset FROM hits ON CONFLICT DO NOTHING RETURNING rule,asset),
 added AS (INSERT INTO tag_asset("assetId","tagId")
 SELECT h.asset,h.tag FROM fresh f JOIN hits h USING(rule,asset)
 WHERE NOT h.exclusive_hit OR NOT EXISTS(SELECT 1 FROM conflicts c WHERE c.asset=h.asset)
 ON CONFLICT DO NOTHING RETURNING "assetId","tagId")
 INSERT INTO fork_asset_tag_source("assetId","tagId",source) SELECT "assetId","tagId",'rule' FROM added`, owner, matched, targets)
	return err
}
