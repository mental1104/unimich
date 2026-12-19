package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

// 未安装扩展表的上游库沿用原写入路径。
func (s *MediaStore) hasTagSources(ctx context.Context) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, "SELECT to_regclass('public.fork_asset_tag_source') IS NOT NULL").Scan(&ok)
	return ok, err
}

// 只记录本次真正插入的关系。重复打标不改变未知来源，任一步出错整条语句回滚。
func (s *MediaStore) insertSourcedTags(ctx context.Context, tags, assets []string, source string, bulk bool) ([]string, error) {
	conflict := ""
	if bulk {
		conflict = " ON CONFLICT DO NOTHING "
	}
	rows, err := s.pool.Query(ctx, `WITH added AS (
 INSERT INTO tag_asset ("tagId","assetId") SELECT t.id,a.id FROM unnest($1::uuid[]) t(id) CROSS JOIN unnest($2::uuid[]) a(id)`+conflict+`
 RETURNING "assetId","tagId")
 INSERT INTO fork_asset_tag_source("assetId","tagId",source)
 SELECT "assetId","tagId",$3 FROM added RETURNING "assetId"::text`, tags, assets, source)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *MediaStore) TagUsage(ctx context.Context, owner string) ([]domain.TagUsage, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id::text,coalesce(s.source,'unknown'),count(*)
 FROM tag t JOIN tag_asset b ON t.id=b."tagId" JOIN asset a ON a.id=b."assetId"
 LEFT JOIN fork_asset_tag_source s ON s."assetId"=a.id AND s."tagId"=t.id
 WHERE t."userId"=$1 AND a."ownerId"=$1 AND a.visibility='timeline' AND a."deletedAt" IS NULL
 GROUP BY 1,2`, owner)
	if err != nil {
		return nil, err
	}
	usage := []domain.TagUsage{}
	defer rows.Close()
	for rows.Next() {
		var v domain.TagUsage
		if err = rows.Scan(&v.ID, &v.Source, &v.Count); err != nil {
			return nil, err
		}
		usage = append(usage, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// 与统一搜索一致，排除过期结果、候选及已有人工反馈的机器命中。
	rows, err = s.pool.Query(ctx, `SELECT m.term,m.source,count(*) FROM fork_semantic_match m
 JOIN fork_semantic_recipe r ON r.id=m.term AND r.epoch=m.epoch
 JOIN fork_semantic_state st ON st.asset=m.asset JOIN asset a ON a.id=m.asset AND st.image=a.checksum
 WHERE m.formal AND st.model=$2 AND a."ownerId"=$1 AND a.visibility='timeline' AND a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT FROM fork_semantic_feedback f WHERE f.asset=m.asset AND f.term=m.term AND f.owner=$1)
 GROUP BY 1,2`, owner, domain.SemanticModel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[string]string{}
	for _, c := range domain.Concepts {
		names[c.ID] = c.ZH
	}
	for rows.Next() {
		var v domain.TagUsage
		if err = rows.Scan(&v.ID, &v.Source, &v.Count); err != nil {
			return nil, err
		}
		// 仅当前语义节点的有效正式命中可生成独立的 DAG 标签。
		v.DAGNode = "semantic"
		v.Concept = names[v.ID]
		if v.Concept != "" {
			usage = append(usage, v)
		}
	}
	return usage, rows.Err()
}
