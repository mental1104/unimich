import { sql, type Kysely } from 'kysely';
import z from 'zod';
import { type GroupKind } from 'src/media-ai/contract.js';
import { assetSourceRevision, fingerprint } from 'src/media-ai/repository.js';
import type { DB } from 'src/schema/index.js';

const digest = z.string().regex(/^[a-f0-9]{64}$/u);
// 字段顺序沿用采样器写入的照片整图清单；不直接序列化 PostgreSQL 重排过的 JSONB 对象。
const frame = z.strictObject({
  source: z.enum(['original', 'embedded-preview', 'fullsize', 'preview']),
  width: z.number().int().positive(),
  height: z.number().int().positive(),
  sha256: digest,
});
const membership = z.object({
  round: z.enum(['membership', 'finalists']),
  frames: z
    .array(z.strictObject({ assetId: z.uuid(), frame }))
    .min(2)
    .max(8),
});
const evidence = z.object({
  provider: z.string().min(1),
  modelId: z.string().min(1),
  inputEvidence: z.object({
    promptVersion: z.string().min(1),
    visualFingerprint: digest,
    rounds: z.array(membership).min(1),
  }),
});

/** 已知视觉分组的来源与存档清单检查；旧记录和未知版本独立列出。 */
interface GroupInputAudit {
  kind: Exclude<GroupKind, 'exact_duplicate'>;
  checked: number;
  missingEvidence: number;
  malformedEvidence: number;
  unknownVersion: number;
  fingerprintChecked: number;
  sourceRevisionMismatch: number;
  visualFingerprintMismatch: number;
}

/**
分页核对视觉分组的目录来源和已保存的实际画面清单；文件级重复不采用此指纹。
@param db 独立评审 PostgreSQL，应允许只读事务。
@param ownerId 仅审计此用户的关系和成员；不读取原片。
@returns 按关系类型聚合的覆盖和差异；缺失证据的历史记录不会当成校验通过。
*/
export async function auditGroupInputs(db: Kysely<DB>, ownerId: string): Promise<GroupInputAudit[]> {
  return db
    .transaction()
    .setAccessMode('read only')
    .setIsolationLevel('repeatable read')
    .execute(async (tx) => {
      const output = new Map<GroupInputAudit['kind'], GroupInputAudit>();
      const base = tx
        .selectFrom('fork_asset_ai_group as g')
        .where('g.ownerId', '=', ownerId)
        .where('g.kind', '!=', 'exact_duplicate')
        .select(['g.id', 'g.kind', 'g.basis', 'g.algorithmVersion', 'g.inputFingerprint'])
        .select(
          sql<[string, string][]>`(
        SELECT coalesce(json_agg(json_build_array(a.id, ${assetSourceRevision}) ORDER BY a.id), '[]'::json)
        FROM fork_asset_ai_group_member m JOIN asset a ON a.id = m."assetId"
        WHERE m."groupId" = g.id AND m.active AND a."ownerId" = g."ownerId"
      )`.as('sources'),
        )
        .orderBy('g.id')
        .limit(100);
      let after: string | undefined;
      while (true) {
        // 只读一页清单；正文、原始文件名、EXIF 以及人工决策都不加载。
        const rows = await (after ? base.where('g.id', '>', after) : base).execute();
        for (const row of rows) {
          if (row.kind === 'exact_duplicate') continue;
          const stats = output.get(row.kind) ?? {
            kind: row.kind,
            checked: 0,
            missingEvidence: 0,
            malformedEvidence: 0,
            unknownVersion: 0,
            fingerprintChecked: 0,
            sourceRevisionMismatch: 0,
            visualFingerprintMismatch: 0,
          };
          output.set(row.kind, stats);
          stats.checked++;
          if (row.basis.inputEvidence === undefined) {
            stats.missingEvidence++;
            continue;
          }
          // 未来格式可能改变输入顺序或字段。只对已经验证过的版本宣称可重算。
          if (!['media-relations-v1', 'media-relations-v2'].includes(row.algorithmVersion)) {
            stats.unknownVersion++;
            continue;
          }
          const parsed = evidence.safeParse(row.basis).data;
          if (!parsed || !digest.safeParse(row.inputFingerprint).success) {
            stats.malformedEvidence++;
            continue;
          }
          const { promptVersion, visualFingerprint, rounds } = parsed.inputEvidence;
          stats.fingerprintChecked++;
          // 视觉候选按资产 UUID 排序。先重算目录身份，再独立检查当时提交的帧清单。
          const source = fingerprint([
            row.algorithmVersion,
            promptVersion,
            parsed.provider,
            parsed.modelId,
            ...row.sources,
          ]);
          if (source !== row.inputFingerprint) stats.sourceRevisionMismatch++;
          const visual = fingerprint([row.inputFingerprint, rounds.map(({ round, frames }) => [round, frames])]);
          if (visual !== visualFingerprint) stats.visualFingerprintMismatch++;
        }
        if (rows.length < 100) break;
        after = rows.at(-1)!.id;
      }
      return output
        .values()
        .toArray()
        .sort((left, right) => left.kind.localeCompare(right.kind));
    });
}
