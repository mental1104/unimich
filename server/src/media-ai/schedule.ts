import type { AnalysisProfile } from 'src/media-ai/contract.js';

/** 控制共用账号的在途模型任务上限；不同阶段可使用更小的固定上限。 */
export class MediaAiLaneLimits {
  private activeLimit: number;
  private cleanRequests = 0;

  /**
  @param poolSize 已构造的通道总数。
  @param stageLimits 各阶段允许的通道数，未设置时沿用通道池大小。
  */
  constructor(
    private readonly poolSize: number,
    private readonly stageLimits?: Readonly<Record<AnalysisProfile, number>>,
  ) {
    this.activeLimit = poolSize;
  }

  /**
  @param profile 即将认领任务的阶段。
  @returns 可用的固定上限与因限流收缩后的账号上限两者中较小者。
  */
  forProfile(profile: AnalysisProfile): number {
    return Math.min(this.activeLimit, this.stageLimits?.[profile] ?? this.poolSize);
  }

  /** 限流或持续无法访问模型时丢弃此前累计的成功次数，从一条通道恢复。 */
  backOff(): void {
    this.activeLimit = 1;
    this.cleanRequests = 0;
  }

  /** 每累计 12 次真实模型成功请求恢复一条通道，不超过池容量。 */
  completed(): void {
    if (++this.cleanRequests < 12) return;
    this.cleanRequests = 0;
    this.activeLimit = Math.min(this.activeLimit + 1, this.poolSize);
  }
}

/**
按照片、分组、视频的顺序轮转。各阶段的批量由调用方设定，所有阶段共用同一组模型连接。
@param stages 按优先顺序排列的批次生成器，每次推进处理一个有界批次。
@param signal 停止信号。当前批次退出后关闭仍挂起的生成器。
*/
export async function runMediaAiBatches(stages: AsyncGenerator<void, void>[], signal: AbortSignal): Promise<void> {
  let active = stages;
  try {
    while (active.length > 0 && !signal.aborted) {
      const remaining: typeof active = [];
      for (const stage of active) {
        if (signal.aborted) return;
        const batch = await stage.next();
        if (!batch.done) remaining.push(stage);
      }
      active = remaining;
    }
  } finally {
    await Promise.all(active.map((stage) => stage.return()));
  }
}
