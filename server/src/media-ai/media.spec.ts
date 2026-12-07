import type { AnalysisManifest, VideoReview } from 'src/media-ai/contract.js';
import {
  matchesVideoEvidence,
  scanVideoScenes,
  videoBoundaries,
  videoPlaybackTiming,
  videoSupplementalSeeks,
} from 'src/media-ai/media.js';
import { validVideoTimeline } from 'src/media-ai/pilot-audit.js';

const unknown = {
  score: null,
  reason: 'No supporting evidence',
  evidence: [],
  confidence: 0,
  issues: [],
  suggestions: [],
};
const unsampled: VideoReview['segments'][number] = {
  index: 0,
  subjects: [],
  action: 'Unobserved',
  motion: 'Unobserved',
  stability: unknown,
  focus: unknown,
  exposure: unknown,
  composition: unknown,
  editingValue: unknown,
  highlightFrameIndices: [],
};

/** 视频结果可引用的画面和可判断的维度由实际采样决定。 */
describe('video review sampling evidence', () => {
  /** 长片跳过镜头扫描；主动取消不能伪装成媒体回退。测试不依赖 FFmpeg。 */
  it('separates duration-based fallback from worker cancellation', async () => {
    const controller = new AbortController();
    await expect(scanVideoScenes('/unused', 180_001, controller.signal)).resolves.toEqual({
      cuts: [],
      outcome: 'duration_limit',
      elapsedMs: 0,
    });
    controller.abort();
    await expect(scanVideoScenes('/unused', 1200, controller.signal)).rejects.toMatchObject({
      code: 'interrupted',
    });
  });

  /** 空片段正面记录证据缺口。 */
  it('accepts an unobserved segment and rejects scores or subjects for it', () => {
    const segment = { startMs: 1000, endMs: 2000, frameIndices: [] };
    expect(matchesVideoEvidence(segment, unsampled)).toBe(true);
    expect(matchesVideoEvidence(segment, { ...unsampled, subjects: ['Visible subject'] })).toBe(false);
    expect(matchesVideoEvidence(segment, { ...unsampled, focus: { ...unknown, score: 3 } })).toBe(false);
  });

  /** 静帧仍可支撑构图，稳定性评级需要不同时间的帧。 */
  it('allows a local highlight but rejects a stability score for a single frame', () => {
    const segment = { startMs: 1000, endMs: 2000, frameIndices: [3] };
    const review = { ...unsampled, composition: { ...unknown, score: 3 }, highlightFrameIndices: [3] };
    expect(matchesVideoEvidence(segment, review)).toBe(true);
    expect(matchesVideoEvidence(segment, { ...review, stability: { ...unknown, score: 3 } })).toBe(false);
    expect(matchesVideoEvidence(segment, { ...review, highlightFrameIndices: [4] })).toBe(false);
    expect(matchesVideoEvidence(segment, { ...review, highlightFrameIndices: [3, 3] })).toBe(false);
  });

  /** 最大镜头数量保留完整时长，空白区间仍有明确的时间窗。 */
  it('gives full ordered coverage using detected cuts or bounded intervals', () => {
    expect(videoBoundaries(4000, [600, 2000, 3900], 'scene-cuts')).toEqual([0, 2000, 4000]);
    expect(videoBoundaries(360_000, [], 'intervals')).toEqual([
      0, 45_000, 90_000, 135_000, 180_000, 225_000, 270_000, 315_000, 360_000,
    ]);
  });

  /** 长空档的帧应留在原片段内，已有覆盖的短片段不消耗预算。 */
  it('fills large gaps inside the original segment, without touching dense segments', () => {
    const segments = [
      { startMs: 0, endMs: 8000, frameTimes: [2000, 6000] },
      { startMs: 8000, endMs: 56_000, frameTimes: [20_000, 44_000] },
    ];
    expect(videoSupplementalSeeks(segments, 14)).toEqual([
      { segmentIndex: 1, startMs: 20_000, endMs: 44_000, seekMs: 32_000 },
    ]);
  });

  /** 所有片段共享预算，最长空档优先，缺帧不允许绕过上限。 */
  it('shares the remaining budget across segments, favoring longer gaps', () => {
    const segments = [
      { startMs: 0, endMs: 18_000, frameTimes: [] },
      { startMs: 18_000, endMs: 90_000, frameTimes: [30_000, 78_000] },
    ];
    expect(videoSupplementalSeeks(segments, 0)).toEqual([]);
    expect(videoSupplementalSeeks(segments, 2)).toEqual([
      { segmentIndex: 1, startMs: 30_000, endMs: 78_000, seekMs: 46_000 },
      { segmentIndex: 1, startMs: 30_000, endMs: 78_000, seekMs: 62_000 },
    ]);
  });

  /** 只有略超两倍目标间距时，只添两帧，避免反复二分成四个小区间。 */
  it('covers a gap just above twice the target with only two additional frames', () => {
    const seeks = videoSupplementalSeeks([{ startMs: 0, endMs: 24_300, frameTimes: [] }], 16);
    expect(seeks.map(({ seekMs }) => seekMs)).toEqual([8100, 16_200]);
  });

  /** 视频流延迟出现时，画面终点需加上容器起点到首帧的差值。 */
  it('retains the video tail on the player timeline when another stream starts sooner', () => {
    expect(
      videoPlaybackTiming({
        format: { start_time: '0.250', duration: '6' },
        streams: [{ start_time: '2.250', duration: '4' }],
      }),
    ).toEqual({ durationMs: 6000, startOffsetMs: 250 });
    expect(
      videoPlaybackTiming({
        format: { start_time: '-1.000', duration: '6' },
        streams: [{ start_time: '0', duration: 'N/A' }],
      }),
    ).toEqual({ durationMs: 6000, startOffsetMs: -1000 });
    expect(
      videoPlaybackTiming({
        format: { start_time: '2', duration: '6' },
        streams: [{ duration: '4' }],
      }),
    ).toEqual({ durationMs: 4000, startOffsetMs: 2000 });
  });

  /** 持久化验收必须找到每一帧的唯一片段，并核对完整时长。 */
  it('rejects out-of-segment frames, gaps and unused frames during the pilot audit', () => {
    const frame = { source: 'video-frame' as const, width: 640, height: 480, sha256: 'fixture', timestampMs: 500 };
    const manifest: AnalysisManifest = {
      mediaType: 'video',
      durationMs: 2000,
      frames: [frame],
      segments: [
        { startMs: 0, endMs: 1000, frameIndices: [0] },
        { startMs: 1000, endMs: 2000, frameIndices: [] },
      ],
    };
    const review: VideoReview = {
      summary: 'Fixture',
      sceneType: 'fixture',
      tags: [],
      recommendation: 'review',
      confidence: 0.5,
      observations: ['One visible frame'],
      inferences: [],
      segments: [unsampled, { ...unsampled, index: 1 }],
    };
    expect(validVideoTimeline(manifest, review)).toBe(true);
    expect(validVideoTimeline({ ...manifest, durationMs: 2001 }, review)).toBe(false);
    expect(validVideoTimeline({ ...manifest, frames: [{ ...frame, timestampMs: 1000 }] }, review)).toBe(false);
    expect(validVideoTimeline({ ...manifest, frames: [frame, frame] }, review)).toBe(false);
  });
});
