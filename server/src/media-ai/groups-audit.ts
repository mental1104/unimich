import { sql, type Kysely } from 'kysely';
import { AssetType, AssetVisibility } from 'src/enum.js';
import type { GroupKind } from 'src/media-ai/contract.js';
import type { DB } from 'src/schema/index.js';

/** 每类已入库分组的覆盖和异常。除 activeMembers 外按组计数。 */
interface GroupAudit {
  kind: GroupKind;
  checked: number;
  confirmed: number;
  activeMembers: number;
  withAlternatives: number;
  memberErrors: number;
  unavailableMembers: number;
  rankingErrors: number;
  missingSelectionEvidence: number;
  rejectedWithSuggestions: number;
  missingInputEvidence: number;
  missingRoundVerdicts: number;
  malformedRounds: number;
  verdictGroupsChecked: number;
  verdictSummaryErrors: number;
  frameErrors: number;
}

/**
核对已入库关系和活动成员。单条查询使用同一个数据库快照；不读取原片或用户决定正文。
@param db 独立评审库。
@param ownerId 评审所属用户的 UUID。
@returns 按关系类型聚合的成员、建议和证据统计。数据库异常直接抛出。
*/
export async function auditGroups(db: Kysely<DB>, ownerId: string): Promise<GroupAudit[]> {
  const { rows } = await sql<GroupAudit>`
    WITH inspected AS (
      -- 历史非活动成员可以保留人工决定，不能参与当前排名和代表成员判定。
      SELECT g.kind, g.accepted, g.confidence, g."representativeAssetId", g.basis,
        count(m."assetId") AS members,
        array_agg(m."assetId"::text ORDER BY m."assetId"::text)
          FILTER (WHERE m."assetId" IS NOT NULL) AS member_ids,
        count(DISTINCT m.rank) AS ranks, min(m.rank) AS first_rank, max(m.rank) AS last_rank,
        count(*) FILTER (WHERE m.role = 'representative') AS representatives,
        count(*) FILTER (WHERE m.role = 'representative' AND m.rank = 1
          AND m."assetId" = g."representativeAssetId") AS valid_representatives,
        count(*) FILTER (WHERE m."aiRecommendation" = 'primary_keep') AS primary_count,
        count(*) FILTER (WHERE m."aiRecommendation" = 'primary_keep' AND m.rank = 1) AS primary_rank_one,
        count(*) FILTER (WHERE m."aiRecommendation" = 'alternative_keep') AS alternatives,
        count(*) FILTER (WHERE m."assetId" IS NOT NULL
          AND (coalesce(btrim(m."selectionReason"), '') = ''
            OR jsonb_typeof(m."comparisonResult"->'evidence') IS DISTINCT FROM 'array'
            OR coalesce(m."aiRecommendation", '') NOT IN
              ('primary_keep', 'alternative_keep', 'review', 'low_priority', 'duplicate_candidate'))) AS no_selection,
        count(*) FILTER (WHERE m."assetId" IS NOT NULL
          AND (a."ownerId" IS DISTINCT FROM g."ownerId" OR a.type <> ${AssetType.Image})) AS wrong_members,
        count(*) FILTER (WHERE a."isOffline" OR a."deletedAt" IS NOT NULL
          OR a.visibility NOT IN (${AssetVisibility.Timeline}, ${AssetVisibility.Archive})) AS unavailable,
        count(*) FILTER (WHERE m.rank IS NOT NULL OR m."aiRecommendation" IS NOT NULL) AS suggestions
      FROM "fork_asset_ai_group" g
      LEFT JOIN "fork_asset_ai_group_member" m ON m."groupId" = g.id AND m.active
      LEFT JOIN asset a ON a.id = m."assetId"
      WHERE g."ownerId" = ${ownerId}::uuid
      GROUP BY g.id
    ), evidence AS (
      -- 精确重复不调用模型。早期视觉结果可以缺少输入证据或单轮判断。
      SELECT inspected.*, kind <> 'exact_duplicate' AS visual,
        coalesce(basis->'inputEvidence'->'rounds', 'null'::jsonb) AS round_payload,
        CASE WHEN kind <> 'exact_duplicate' AND jsonb_typeof(basis->'inputEvidence'->'rounds') = 'array'
          THEN basis->'inputEvidence'->'rounds' ELSE '[]'::jsonb END AS rounds
      FROM inspected
    ), summary AS (
      -- 只用完整且有效的逐轮判断重算整组结论，旧记录与格式错误另有独立计数。
      SELECT evidence.*, rollup.*
      FROM evidence
      CROSS JOIN LATERAL (
        SELECT count(*) AS round_count,
          count(*) FILTER (WHERE verdict IS NULL OR verdict = 'null'::jsonb) AS missing_verdicts,
          count(*) FILTER (WHERE coalesce(round_type, '') NOT IN ('membership', 'finalists')
            OR jsonb_typeof(frames) IS DISTINCT FROM 'array' OR frames = '[]'::jsonb
            OR (verdict IS NOT NULL AND verdict <> 'null'::jsonb AND NOT (
              jsonb_typeof(verdict->'accepted') IS NOT DISTINCT FROM 'boolean'
              AND coalesce(round_confidence BETWEEN 0 AND 1, false)
              AND jsonb_typeof(verdict->'reason') IS NOT DISTINCT FROM 'string'
              AND btrim(verdict->>'reason') <> ''
            ))) AS malformed_rounds,
          bool_and(verdict->'accepted' = 'true'::jsonb) AS accepted_by_rounds,
          min(round_confidence) AS lowest_confidence
        FROM (
          SELECT value->>'round' AS round_type, value->'frames' AS frames, value->'verdict' AS verdict,
            CASE WHEN jsonb_typeof(value->'verdict'->'confidence') = 'number'
              THEN (value->'verdict'->>'confidence')::numeric END AS round_confidence
          FROM jsonb_array_elements(rounds)
        ) AS entries
      ) AS rollup
    )
    SELECT kind, count(*)::integer AS checked,
      count(*) FILTER (WHERE accepted)::integer AS confirmed,
      sum(members)::integer AS "activeMembers",
      count(*) FILTER (WHERE accepted AND alternatives > 0)::integer AS "withAlternatives",
      count(*) FILTER (WHERE members < 2 OR wrong_members > 0
        OR basis->'memberCount' IS DISTINCT FROM to_jsonb(members))::integer AS "memberErrors",
      count(*) FILTER (WHERE unavailable > 0)::integer AS "unavailableMembers",
      count(*) FILTER (WHERE accepted AND (ranks <> members OR first_rank IS DISTINCT FROM 1
        OR last_rank IS DISTINCT FROM members OR representatives <> 1 OR valid_representatives <> 1
        OR primary_count <> 1 OR primary_rank_one <> 1))::integer AS "rankingErrors",
      count(*) FILTER (WHERE accepted AND no_selection > 0)::integer AS "missingSelectionEvidence",
      count(*) FILTER (WHERE NOT accepted AND ("representativeAssetId" IS NOT NULL
        OR suggestions > 0 OR representatives > 0))::integer AS "rejectedWithSuggestions",
      count(*) FILTER (WHERE visual AND NOT (basis ? 'inputEvidence'))::integer AS "missingInputEvidence",
      count(*) FILTER (WHERE missing_verdicts > 0)::integer AS "missingRoundVerdicts",
      count(*) FILTER (WHERE visual AND basis ? 'inputEvidence' AND (
        jsonb_typeof(round_payload) <> 'array' OR round_count = 0 OR malformed_rounds > 0
      ))::integer AS "malformedRounds",
      count(*) FILTER (WHERE round_count > 0 AND missing_verdicts = 0
        AND malformed_rounds = 0)::integer AS "verdictGroupsChecked",
      -- 数据库整组置信度使用 real，允许这一精度下的小数舍入。
      count(*) FILTER (WHERE round_count > 0 AND missing_verdicts = 0 AND malformed_rounds = 0
        AND (accepted IS DISTINCT FROM accepted_by_rounds
          OR abs(confidence::double precision::numeric - lowest_confidence) > 0.000001)
      )::integer AS "verdictSummaryErrors",
      -- 成员比较本身必须覆盖全组，决选不能补齐缺失成员。大组各批第一张都应是同一参照。
      count(*) FILTER (WHERE round_count > 0 AND (
        SELECT array_agg(DISTINCT frame.value->>'assetId' ORDER BY frame.value->>'assetId')
            IS DISTINCT FROM member_ids
          OR array_agg(DISTINCT frame.value->>'assetId' ORDER BY frame.value->>'assetId')
            FILTER (WHERE batch.value->>'round' = 'membership') IS DISTINCT FROM member_ids
          OR (members > 8 AND count(DISTINCT batch.value->'frames'->0->>'assetId')
            FILTER (WHERE batch.value->>'round' = 'membership') <> 1)
          OR bool_or(
            coalesce(frame.value->'frame'->>'sha256', '') !~ '^[a-f0-9]{64}$'
            OR coalesce(frame.value->'frame'->>'width', '') !~ '^[1-9][0-9]*$'
            OR coalesce(frame.value->'frame'->>'height', '') !~ '^[1-9][0-9]*$'
          )
        FROM jsonb_array_elements(rounds) AS batch(value)
        CROSS JOIN LATERAL jsonb_array_elements(
          CASE WHEN jsonb_typeof(batch.value->'frames') = 'array' THEN batch.value->'frames' ELSE '[]'::jsonb END
        ) AS frame(value)
      ))::integer AS "frameErrors"
    FROM summary GROUP BY kind ORDER BY kind
  `.execute(db);
  return rows;
}
