import { sql } from 'kysely';
import {
  photoReview,
  pipelineVersionFor,
  videoReview,
  type AnalysisManifest,
  type AnalysisProfile,
  type VideoReview,
} from 'src/media-ai/contract.js';
import { matchesVideoEvidence } from 'src/media-ai/media.js';
import type { MediaAiRepository } from 'src/media-ai/repository.js';

/** 验收门槛变化时使此前的自动全量授权失效。 */
export const pilotAuditVersion = 1;

/**
检查视频结果与实际模型输入是否可以对照。
@param manifest 持久化的输入。时间以原视频起点为零。
@param review 当前版本的视频评审。
@returns 片段覆盖完整时长、各帧归属唯一且模型引用有效时为 true。
*/
export function validVideoTimeline(manifest: AnalysisManifest, review: VideoReview): boolean {
  const { segments, frames, durationMs } = manifest;
  if (
    manifest.mediaType !== 'video' ||
    !durationMs ||
    !segments?.length ||
    frames.length === 0 ||
    segments.length !== review.segments.length
  )
    return false;
  const covered = new Set<number>();
  let end = 0;
  for (const [index, segment] of segments.entries()) {
    const result = review.segments[index];
    if (
      segment.startMs !== end ||
      segment.endMs <= end ||
      result.index !== index ||
      !matchesVideoEvidence(segment, result)
    )
      return false;
    let previous = -1;
    for (const frameIndex of segment.frameIndices) {
      const time = frames[frameIndex]?.timestampMs;
      if (
        time === undefined ||
        time < segment.startMs ||
        time >= segment.endMs ||
        time <= previous ||
        covered.has(frameIndex)
      )
        return false;
      covered.add(frameIndex);
      previous = time;
    }
    end = segment.endMs;
  }
  return end === durationMs && covered.size === frames.length;
}

/**
对试运行资产计算门槛和质量证据。只向调用方返回聚合，适合定时与只读验收。
@param catalog 分析、队列、人工决定所在的独立数据库。
@param ownerId 试运行资产所属用户。
@param pilot 原始照片与视频样本名单。
@returns 交付率、视觉证据、同输入分差、分组检查和自动扩大判定。
*/
export async function auditPilot(catalog: MediaAiRepository, ownerId: string, pilot: Map<AnalysisProfile, string[]>) {
  const photos = pilot.get('photo') ?? [];
  const videos = pilot.get('video') ?? [];
  const samples = await catalog.db
    .selectFrom('fork_asset_ai_analysis as r')
    .innerJoin('asset as a', 'a.id', 'r.assetId')
    .where('a.ownerId', '=', ownerId)
    .where((eb) =>
      eb.or([
        eb.and([
          eb('r.analysisProfile', '=', 'photo'),
          sql<boolean>`r."assetId" = any(${'{' + photos.join(',') + '}'}::uuid[])`,
        ]),
        eb.and([
          eb('r.analysisProfile', '=', 'video'),
          sql<boolean>`r."assetId" = any(${'{' + videos.join(',') + '}'}::uuid[])`,
        ]),
      ]),
    )
    .select(['r.analysisProfile', 'r.pipelineVersion', 'r.result', 'r.inputManifest', 'r.inputFingerprint'])
    .execute();

  const genres = new Set<string>();
  const scores = new Map<string, (number | null)[][]>();
  let photoSuccess = 0;
  let photoEvidence = 0;
  let videoSuccess = 0;
  let videoEvidence = 0;
  let videoTimelineErrors = 0;
  for (const row of samples) {
    if (row.pipelineVersion !== pipelineVersionFor(row.analysisProfile)) continue;
    if (row.analysisProfile === 'photo') {
      const parsed = photoReview.safeParse(row.result);
      if (!parsed.success) continue;
      const review = parsed.data;
      photoSuccess++;
      if (review.observations.length > 0 && review.focus.evidence.length > 0 && review.composition.evidence.length > 0)
        photoEvidence++;
      for (const genre of review.genres) genres.add(genre);
      const matching = scores.get(row.inputFingerprint) ?? [];
      matching.push([review.technical.score, review.aesthetic.score, review.keeper.score]);
      scores.set(row.inputFingerprint, matching);
    } else {
      const parsed = videoReview.safeParse(row.result);
      if (!parsed.success || !validVideoTimeline(row.inputManifest, parsed.data)) {
        videoTimelineErrors++;
        continue;
      }
      videoSuccess++;
      if (parsed.data.observations.length > 0) videoEvidence++;
    }
  }

  let identicalInputPairs = 0;
  let scoreDisagreementPairs = 0;
  for (const matching of scores.values()) {
    for (const [index, left] of matching.entries()) {
      for (const right of matching.slice(index + 1)) {
        identicalInputPairs++;
        if (
          left.some((score, i) =>
            score === null || right[i] === null ? score !== right[i] : Math.abs(score - right[i]) > 1,
          )
        )
          scoreDisagreementPairs++;
      }
    }
  }

  const groups = await sql<{ kind: string; reviewed: number; accepted: number }>`
    SELECT g.kind, count(*)::integer AS reviewed, count(*) FILTER (WHERE g.accepted)::integer AS accepted
    FROM "fork_asset_ai_group" g
    WHERE g."ownerId" = ${ownerId}::uuid
      AND (SELECT count(*) FROM "fork_asset_ai_group_member" m
        WHERE m."groupId" = g.id AND m.active AND m."assetId" = any(${'{' + photos.join(',') + '}'}::uuid[])
        AND m."selectionReason" IS NOT NULL) >= 2
    GROUP BY g.kind ORDER BY g.kind
  `.execute(catalog.db);
  const groupResults = {
    reviewed: groups.rows.reduce((sum, row) => sum + row.reviewed, 0),
    accepted: groups.rows.reduce((sum, row) => sum + row.accepted, 0),
    byKind: groups.rows,
  };
  const count = photos.length + videos.length;
  // 少量重复仅能提示差异，足够多的同输入对出现系统性分差时才阻止扩大。
  const consistent = identicalInputPairs < 5 || scoreDisagreementPairs <= identicalInputPairs * 0.2;
  const passed =
    count >= 300 &&
    count <= 500 &&
    photos.length > 0 &&
    videos.length > 0 &&
    photoSuccess >= photos.length * 0.92 &&
    videoSuccess >= videos.length * 0.92 &&
    photoEvidence >= photoSuccess * 0.9 &&
    videoEvidence >= videoSuccess * 0.95 &&
    genres.size >= 5 &&
    videoTimelineErrors === 0 &&
    consistent;
  return {
    count,
    passed,
    photo: { expected: photos.length, success: photoSuccess, evidence: photoEvidence, genres: genres.size },
    video: {
      expected: videos.length,
      success: videoSuccess,
      evidence: videoEvidence,
      timelineErrors: videoTimelineErrors,
    },
    scoreConsistency: { identicalInputPairs, scoreDisagreementPairs, consistent },
    groups: groupResults,
  };
}
