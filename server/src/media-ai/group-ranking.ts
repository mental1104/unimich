import { AnalysisError, type GroupReview } from 'src/media-ai/contract.js';
import type { VisionProvider } from 'src/media-ai/provider.js';

/** 调用方按给定顺序提供图像，复核轮只输入上一轮的首选。 */
type ReviewBatch = (indices: number[], round: 'membership' | 'finalists') => Promise<GroupReview>;

/** 大组可以用批量执行器处理独立成员轮，结果须按输入批次顺序返回。 */
type ReviewMembership = (batches: number[][]) => Promise<GroupReview[]>;

/**
@param batches 以相同参照组成的独立成员比较批次，按原有顺序排列。
@param primary 当前种子已独占的通道。
@param idle 当前页已经结束认领的通道，借出时从集合移除，当前窗口结束后归还。
@param review 使用指定通道完成一轮采样和模型比较。
@returns 原顺序的结果。窗口内失败时先让已启动的请求收尾，再抛出错误且不提交下一窗口。
*/
export async function reviewMembershipWithIdleLanes(
  batches: number[][],
  primary: VisionProvider,
  idle: VisionProvider[],
  review: (indices: number[], provider: VisionProvider) => Promise<GroupReview>,
): Promise<GroupReview[]> {
  const results: GroupReview[] = [];
  for (let offset = 0; offset < batches.length;) {
    const borrowed = idle.splice(0, batches.length - offset - 1);
    const lanes = [primary, ...borrowed];
    try {
      const window = await Promise.allSettled(lanes.map(async (lane, index) => review(batches[offset + index], lane)));
      // 同一窗口中若有多种错误，优先让现有调度执行提供方限流退避。
      const limited = window.find(
        (result) =>
          result.status === 'rejected' &&
          result.reason instanceof AnalysisError &&
          result.reason.code === 'rate_limited',
      );
      if (limited?.status === 'rejected') throw limited.reason;
      for (const result of window) {
        if (result.status === 'rejected') throw result.reason;
        results.push(result.value);
      }
    } finally {
      idle.push(...borrowed);
    }
    offset += lanes.length;
  }
  return results;
}

/**
让所有成员接受视觉比较，并用共同参照检查整个候选组的关系。
@param count 候选成员数，至少两个，索引从零起。
@param review 调用单轮复核。返回成员索引对应本轮输入顺序。
@param reviewMembership 可选的大组成员轮执行器。决选继续使用单轮复核。
@returns 整组关系判断和成员建议。大组的其余排名采用分轮证据，首选经过决选。
*/
export async function rankGroup(
  count: number,
  review: ReviewBatch,
  reviewMembership?: ReviewMembership,
): Promise<GroupReview> {
  const batchSize = 8;
  if (count <= batchSize)
    return review(
      Array.from({ length: count }, (_, index) => index),
      'membership',
    );

  const members = new Map<number, GroupReview['members'][number]>();
  let finalists: number[] = [];
  let confidence = 1;
  let accepted = true;
  let reason = '';
  const batches: number[][] = [];
  for (let offset = 1; offset < count; offset += batchSize - 1) {
    const length = Math.min(batchSize - 1, count - offset);
    batches.push([0, ...Array.from({ length }, (_, index) => offset + index)]);
  }
  const reviewed = await reviewMembership?.(batches);
  for (const [index, indices] of batches.entries()) {
    const batch = reviewed ? reviewed[index] : await review(indices, 'membership');
    confidence = Math.min(confidence, batch.confidence);
    if (!batch.accepted && accepted) reason = batch.reason;
    accepted &&= batch.accepted;
    for (const member of batch.members) {
      const index = indices[member.imageIndex];
      if (!members.has(index)) members.set(index, { ...member, imageIndex: index });
      if (member.rank === 1) finalists.push(index);
    }
  }

  // 各批首选都参加复核。若任一组否定共同关系，保留候选证据，由用户复核。
  finalists = [...new Set(finalists)];
  if (finalists.length === 0) throw new AnalysisError('invalid_result');
  const finalistRanks = new Map<number, number>();
  let finalReason = '';
  while (accepted && finalists.length > 1) {
    const next: number[] = [];
    for (let offset = 0; offset < finalists.length; offset += batchSize) {
      const indices = finalists.slice(offset, offset + batchSize);
      if (indices.length === 1) {
        next.push(indices[0]);
        continue;
      }
      const batch = await review(indices, 'finalists');
      confidence = Math.min(confidence, batch.confidence);
      accepted = batch.accepted;
      if (!accepted) {
        reason = batch.reason;
        break;
      }
      finalReason = batch.reason;
      for (const member of batch.members) {
        const index = indices[member.imageIndex];
        const previous = members.get(index)!;
        members.set(index, {
          ...member,
          imageIndex: index,
          comparison: [...new Set([...previous.comparison, ...member.comparison])].slice(-12),
        });
        if (finalists.length <= batchSize) finalistRanks.set(index, member.rank);
        if (member.rank === 1) next.push(index);
      }
    }
    if (accepted && next.length === 0) throw new AnalysisError('invalid_result');
    if (accepted) finalists = next;
  }

  const winner = finalists[0];
  const ranked = members
    .values()
    .toArray()
    .sort(
      (left, right) =>
        (left.imageIndex === winner ? 0 : (finalistRanks.get(left.imageIndex) ?? batchSize + left.rank)) -
          (right.imageIndex === winner ? 0 : (finalistRanks.get(right.imageIndex) ?? batchSize + right.rank)) ||
        left.imageIndex - right.imageIndex,
    );
  return {
    accepted,
    confidence,
    reason: accepted ? finalReason || '各批次均确认与共同参照的关系' : reason,
    members: ranked.map((member, index) => ({
      ...member,
      rank: index + 1,
      recommendation:
        member.imageIndex === winner
          ? 'primary_keep'
          : member.recommendation === 'primary_keep'
            ? 'alternative_keep'
            : member.recommendation,
    })),
  };
}
