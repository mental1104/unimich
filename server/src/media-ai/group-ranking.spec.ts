import { AnalysisError, type GroupReview } from 'src/media-ai/contract.js';
import { rankGroup, reviewMembershipWithIdleLanes } from 'src/media-ai/group-ranking.js';
import type { VisionProvider } from 'src/media-ai/provider.js';

/**
@param indices 当前模型请求的成员顺序。
@param evidence 当前批次的证据标记。
@returns 模拟可复现的组内排序，序号最大者为本批首选。
*/
function fixture(indices: number[], evidence: string): GroupReview {
  return {
    accepted: true,
    confidence: 0.9,
    reason: evidence,
    members: indices.map((_, index) => ({
      imageIndex: index,
      rank: indices.length - index,
      recommendation: index === indices.length - 1 ? 'primary_keep' : 'review',
      selectionReason: evidence,
      comparison: [evidence],
    })),
  };
}

/** 比较大组时每位成员都有直接画面证据，候选身份以共同参照复核。 */
describe('media AI group ranking', () => {
  /** 17 张图均进入比较，各组首选进入决选，发布时只有一个首选且每张图都有理由。 */
  it('compares all members and ranks the batch winners in a final review', async () => {
    const review = vi.fn((indices: number[], round: 'membership' | 'finalists') =>
      Promise.resolve(fixture(indices, round)),
    );
    const result = await rankGroup(17, review);
    expect(review.mock.calls).toEqual([
      [[0, 1, 2, 3, 4, 5, 6, 7], 'membership'],
      [[0, 8, 9, 10, 11, 12, 13, 14], 'membership'],
      [[0, 15, 16], 'membership'],
      [[7, 14, 16], 'finalists'],
    ]);
    expect(result.accepted).toBe(true);
    expect(result.members.map(({ rank }) => rank)).toEqual(Array.from({ length: 17 }, (_, index) => index + 1));
    expect(result.members[0]).toMatchObject({
      imageIndex: 16,
      recommendation: 'primary_keep',
      comparison: ['membership', 'finalists'],
    });
    expect(result.members.filter((member) => member.recommendation === 'primary_keep')).toHaveLength(1);
    expect(new Set(result.members.map(({ imageIndex }) => imageIndex)).size).toBe(17);
  });

  /** 任一批否定共同关系时保留画面比较证据，整组仍待复核。 */
  it('rejects a mixed relationship while retaining observations for every member', async () => {
    const review = vi.fn((indices: number[]) =>
      Promise.resolve({
        ...fixture(indices, 'Compared visually'),
        ...(indices.includes(8) && { accepted: false, reason: 'Distinct scene in the second batch' }),
      }),
    );
    const result = await rankGroup(9, review);
    expect(review).toHaveBeenCalledTimes(2);
    expect(result).toMatchObject({ accepted: false, reason: 'Distinct scene in the second batch' });
    expect(result.members).toHaveLength(9);
  });

  /** 一个窗口失败后不发后续轮次，等待已借用的通道退出，并保留限流错误供调度退避。 */
  it('waits for a borrowed lane to settle and stops after a failed window', async () => {
    const primary: VisionProvider = { id: 'fixture', model: 'fixture', review: vi.fn(), close: vi.fn() };
    const borrowed = { ...primary };
    const idle = [borrowed];
    const started = Promise.withResolvers<void>();
    const release = Promise.withResolvers<void>();
    /** @param indices 当轮成员。@param lane 实际分配的通道。@returns 当轮失败，用于验证等待与清理顺序。 */
    const review = vi.fn(async (indices: number[], lane: VisionProvider) => {
      if (lane === primary) throw new AnalysisError('invalid_result');
      expect(indices).toEqual([0, 2]);
      started.resolve();
      await release.promise;
      throw new AnalysisError('rate_limited');
    });
    const work = reviewMembershipWithIdleLanes(
      [
        [0, 1],
        [0, 2],
        [0, 3],
      ],
      primary,
      idle,
      review,
    );
    const failed = expect(work).rejects.toMatchObject({ code: 'rate_limited' });
    try {
      await started.promise;
      expect(idle).toEqual([]);
      expect(review).toHaveBeenCalledTimes(2);
    } finally {
      release.resolve();
      await failed;
    }
    expect(idle).toEqual([borrowed]);
    expect(review).toHaveBeenCalledTimes(2);
  });
});
