import type { QueueResponseDto } from '@immich/sdk';

export type PipelineHistory = {
  timestamp: number;
  progress: NonNullable<QueueResponseDto['metadataProgress']>;
};

// 仅缓存此管理员在当前标签页看过的数据库汇总。运行状态和可执行命令始终取实时响应。
export function readHistory(key: string): PipelineHistory | undefined {
  try {
    const value = JSON.parse(sessionStorage.getItem(key) ?? 'null') as PipelineHistory | null;
    if (
      value &&
      Number.isFinite(value.timestamp) &&
      Number.isFinite(value.progress?.completed) &&
      value.progress.pipeline
    ) {
      return value;
    }
  } catch {
    // 浏览器禁用存储或旧数据损坏时直接等待本轮统计。
  }
}

export function saveHistory(key: string, history: PipelineHistory) {
  try {
    sessionStorage.setItem(key, JSON.stringify(history));
  } catch {
    // 存储不可用时仍可使用页面内的上次成功结果。
  }
}
