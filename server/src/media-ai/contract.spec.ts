import z from 'zod';
import { photoReview, videoReview } from 'src/media-ai/contract.js';

const summary = {
  summary: 'Review fixture',
  sceneType: 'still_life',
  tags: ['fixture'],
  recommendation: 'keep',
  confidence: 0.8,
  observations: ['Visible subject'],
  inferences: [],
} as const;
const scored = {
  score: 3,
  reason: 'Clear edges',
  evidence: ['Visible edges around the subject'],
  confidence: 0.8,
  issues: [],
  suggestions: [],
};
const unscored = { ...scored, score: null, reason: 'Insufficient detail', evidence: [] };

/** 保存的每个数值必须带有画面依据，无法评分仍可写明原因。 */
describe('media AI scoring evidence', () => {
  /** 样图保留合法的多题材和空对焦分，拒绝有分但无据的曝光判断。 */
  it('checks numeric photo dimensions without requiring an unsupported score', () => {
    const photo = {
      ...summary,
      genres: ['everyday', 'architecture'],
      content: { subjects: ['A window'], action: 'Still', environment: 'Room', narrative: 'None', unusualElements: [] },
      focus: unscored,
      exposure: scored,
      composition: scored,
      lightColor: scored,
      technical: scored,
      aesthetic: scored,
      keeper: scored,
      editing: {
        worthwhile: null,
        crop: 'None',
        tonalRecovery: 'None',
        color: 'None',
        monochrome: 'None',
        localAdjustments: [],
        irreversibleIssues: [],
      },
    };
    expect(photoReview.safeParse(photo).success).toBe(true);
    const invalid = photoReview.safeParse({ ...photo, exposure: { ...scored, evidence: [] } });
    expect(invalid.error?.issues).toMatchObject([{ code: 'custom', path: ['exposure', 'evidence'] }]);
  });

  /** 无依据的单片段评分须拒绝，已声明证据不足的稳定性仍保留。 */
  it('checks video evidence per segment', () => {
    const segment = {
      index: 0,
      subjects: ['A window'],
      action: 'Still view',
      motion: 'Uncertain',
      stability: unscored,
      focus: scored,
      exposure: scored,
      composition: scored,
      editingValue: scored,
      highlightFrameIndices: [0],
    };
    expect(videoReview.safeParse({ ...summary, segments: [segment] }).success).toBe(true);
    const invalid = videoReview.safeParse({
      ...summary,
      segments: [{ ...segment, editingValue: { ...scored, evidence: [] } }],
    });
    expect(invalid.error?.issues).toMatchObject([
      { code: 'custom', path: ['segments', 0, 'editingValue', 'evidence'] },
    ]);
  });

  /** 模型连接仍能导出照片和视频的 JSON Schema。 */
  it('keeps both response schemas serializable for the provider', () => {
    for (const schema of [photoReview, videoReview]) {
      expect(z.toJSONSchema(schema, { target: 'draft-7' })).toMatchObject({ type: 'object' });
    }
  });
});
