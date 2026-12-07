import { sql, type Kysely } from 'kysely';
import z from 'zod';
import { AssetType, AssetVisibility } from 'src/enum.js';
import {
  photoReview,
  pipelineVersionFor,
  profiles,
  promptVersion,
  schemaVersion,
  videoReview,
  type AnalysisProfile,
} from 'src/media-ai/contract.js';
import { validVideoTimeline } from 'src/media-ai/pilot-audit.js';
import { analysisRevision, assetSourceRevision, fingerprint } from 'src/media-ai/repository.js';
import type { DB } from 'src/schema/index.js';

const pixelSize = z.number().int().positive();
const position = z.number().int().nonnegative();
const frame = z.strictObject({
  width: pixelSize,
  height: pixelSize,
  sha256: z.string().regex(/^[a-f0-9]{64}$/),
});

// 输入清单是持久化 JSON。先判定帧与片段字段的运行时形状，再验证视频时间引用。
const photoManifest = z.strictObject({
  mediaType: z.literal('photo'),
  frames: z
    .array(
      frame.extend({
        source: z.enum(['original', 'embedded-preview', 'fullsize', 'preview']),
        crop: z.strictObject({ left: position, top: position, width: pixelSize, height: pixelSize }).optional(),
      }),
    )
    .min(1),
});
const videoManifest = z.strictObject({
  mediaType: z.literal('video'),
  frames: z.array(frame.extend({ source: z.literal('video-frame'), timestampMs: position })).min(1),
  durationMs: position.positive(),
  segments: z.array(z.strictObject({ startMs: position, endMs: position, frameIndices: z.array(position) })).min(1),
  scanMode: z.enum(['scene-cuts', 'intervals']),
});

/**
重建版本 1 采样器的字段顺序；PostgreSQL JSONB 的键顺序不能直接用于计算原指纹。
@param manifest 已通过结构验证的照片或视频实际输入清单。
@returns 顺序与原采样器输出一致的对象，保留帧和片段的原顺序。
*/
function originalManifest(manifest: z.infer<typeof photoManifest> | z.infer<typeof videoManifest>) {
  if (manifest.mediaType === 'photo') {
    return {
      mediaType: manifest.mediaType,
      frames: manifest.frames.map(({ source, width, height, sha256, crop }) => ({
        source,
        width,
        height,
        sha256,
        ...(crop && { crop: { left: crop.left, top: crop.top, width: crop.width, height: crop.height } }),
      })),
    };
  }
  return {
    mediaType: manifest.mediaType,
    frames: manifest.frames.map(({ source, width, height, sha256, timestampMs }) => ({
      source,
      width,
      height,
      sha256,
      timestampMs,
    })),
    segments: manifest.segments.map(({ startMs, endMs, frameIndices }) => ({ startMs, endMs, frameIndices })),
    durationMs: manifest.durationMs,
    scanMode: manifest.scanMode,
  };
}

/** 每个 Profile 的覆盖及质量计数；一条记录可以同时命中多个问题。 */
interface ResultAudit {
  eligible: number;
  checked: number;
  missing: number;
  versionMismatch: number;
  sourceRevisionChecked: number;
  staleSourceRevision: number;
  invalidResult: number;
  projectionErrors: number;
  manifestErrors: number;
  fingerprintChecked: number;
  fingerprintErrors: number;
  timelineErrors: number;
  withEvidence: number;
}

const pageSize = 250;

/**
分页审计已提交的单件评审，和全量调度使用相同的在线、可见及所有者范围。
@param db 只读审计的目标库，应为独立评审库。
@param ownerId 资产所属用户的 UUID。
@param includeHidden 是否同全量运行一样纳入隐藏媒体。
@returns 分类型的覆盖、版本与质量计数，不包含资产键或评审内容。数据库错误直接抛出。
*/
export async function auditResults(db: Kysely<DB>, ownerId: string, includeHidden: boolean) {
  // 进程可在审计期间继续提交；分母和所有分页在同一个只读快照内对齐。
  return db
    .transaction()
    .setAccessMode('read only')
    .setIsolationLevel('repeatable read')
    .execute(async (tx) => {
      const output = {} as Record<AnalysisProfile, ResultAudit>;
      for (const profile of profiles) {
        const scope = tx
          .selectFrom('asset as a')
          .where('a.ownerId', '=', ownerId)
          .where('a.type', '=', profile === 'photo' ? AssetType.Image : AssetType.Video)
          .where('a.isOffline', '=', false)
          .where('a.deletedAt', 'is', null)
          .where(
            'a.visibility',
            'in',
            includeHidden
              ? [AssetVisibility.Timeline, AssetVisibility.Archive, AssetVisibility.Hidden]
              : [AssetVisibility.Timeline, AssetVisibility.Archive],
          );
        const { eligible } = await scope
          .select(sql<number>`count(*)::integer`.as('eligible'))
          .executeTakeFirstOrThrow();
        const stats: ResultAudit = {
          eligible,
          checked: 0,
          missing: 0,
          versionMismatch: 0,
          sourceRevisionChecked: 0,
          staleSourceRevision: 0,
          invalidResult: 0,
          projectionErrors: 0,
          manifestErrors: 0,
          fingerprintChecked: 0,
          fingerprintErrors: 0,
          timelineErrors: 0,
          withEvidence: 0,
        };
        const query = scope
          .innerJoin('fork_asset_ai_analysis as r', 'r.assetId', 'a.id')
          .where('r.analysisProfile', '=', profile)
          .select([
            'r.assetId',
            'r.schemaVersion',
            'r.pipelineVersion',
            'r.promptVersion',
            'r.sourceChecksum',
            'r.sourceRevision',
            'r.provider',
            'r.modelId',
            'r.inputFingerprint',
            'r.result',
            'r.inputManifest',
            'r.summary',
            'r.sceneType',
            'r.tags',
            'r.recommendation',
            'r.confidence',
            'r.technicalScore',
            'r.aestheticScore',
            'r.keeperScore',
            assetSourceRevision.as('catalogSourceRevision'),
          ])
          .orderBy('r.assetId')
          .limit(pageSize);

        // 每页仅传输定量 JSONB，审计内存不随图库规模增长。
        let after: string | undefined;
        while (true) {
          const rows = await (after ? query.where('r.assetId', '>', after) : query).execute();
          for (const row of rows) {
            stats.checked++;
            if (
              row.schemaVersion !== schemaVersion ||
              row.pipelineVersion !== pipelineVersionFor(profile) ||
              row.promptVersion !== promptVersion
            )
              stats.versionMismatch++;

            const providerKey = row.provider + ':' + row.modelId;
            const knownInputVersion =
              row.schemaVersion === 1 &&
              (row.pipelineVersion === 'media-ai-v1' ||
                (profile === 'video' && row.pipelineVersion === 'media-ai-video-v2'));
            if (knownInputVersion) {
              stats.sourceRevisionChecked++;
              // 使用已保存的格式版本，算法升级只计入 versionMismatch。目录变化仍可独立检出。
              if (row.sourceRevision !== analysisRevision(row.catalogSourceRevision, profile, providerKey, row))
                stats.staleSourceRevision++;
            }

            // 旧版本仍可读，版本差异与当前契约下的实际问题分开统计。
            const manifest = (profile === 'photo' ? photoManifest : videoManifest).safeParse(row.inputManifest);
            if (!manifest.success) stats.manifestErrors++;
            // 只重算已知版本的原始序列；无法重建的新版本另由版本差异统计。
            if (manifest.success && knownInputVersion) {
              stats.fingerprintChecked++;
              const expected = fingerprint([
                row.sourceChecksum,
                profile,
                originalManifest(manifest.data),
                providerKey,
                row.schemaVersion,
                row.pipelineVersion,
                row.promptVersion,
              ]);
              if (row.inputFingerprint !== expected) stats.fingerprintErrors++;
            }
            const result = (profile === 'photo' ? photoReview : videoReview).safeParse(row.result);
            if (!result.success) {
              stats.invalidResult++;
              continue;
            }
            const review = result.data;
            const tags = [...new Set(review.tags)];
            const photo = 'technical' in review ? review : undefined;
            if (
              row.summary !== review.summary ||
              row.sceneType !== review.sceneType ||
              row.recommendation !== review.recommendation ||
              Math.abs(row.confidence - review.confidence) > 1e-6 ||
              row.tags.length !== tags.length ||
              row.tags.some((tag, index) => tag !== tags[index]) ||
              row.technicalScore !== (photo?.technical.score ?? null) ||
              row.aestheticScore !== (photo?.aesthetic.score ?? null) ||
              row.keeperScore !== (photo?.keeper.score ?? null)
            )
              stats.projectionErrors++;
            if (
              review.observations.length > 0 &&
              (!photo || (photo.focus.evidence.length > 0 && photo.composition.evidence.length > 0))
            )
              stats.withEvidence++;
            if ('segments' in review && manifest.success && !validVideoTimeline(manifest.data, review))
              stats.timelineErrors++;
          }
          if (rows.length < pageSize) break;
          after = rows.at(-1)!.assetId;
        }
        stats.missing = stats.eligible - stats.checked;
        output[profile] = stats;
      }
      return output;
    });
}
