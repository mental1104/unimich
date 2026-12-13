import { getBaseUrl } from '@immich/sdk';

/** 日期固化独立叶子节点的实时统计；不改动官方 SDK 的队列枚举。 */
export interface TimelineDateProgress {
  enabled: boolean;
  total: number;
  videos?: number;
  videoDates?: number;
  hiddenVideos?: number;
  databaseOnly?: number;
  linked?: number;
  videoConfirmed?: number;
  videoExisting?: number;
  videoProcessed?: number;
  videoDatabaseOnly?: number;
  videoMissing?: number;
  videoFailed?: number;
  frozen: number;
  completed: number;
  skipped: number;
  existing?: number;
  written?: number;
  protected?: number;
  unsupported?: number;
  failed: number;
  running: number;
  queued: number;
  backfill: boolean;
  activatedAt: string | null;
  state: 'disabled' | 'paused' | 'running' | 'queued' | 'failed' | 'idle';
}
export type TimelineDateCommand = 'start' | 'pause' | 'resume' | 'retry';

/**
@param command 省略时只读取；start 显式检查存量，其他命令只操作本节点。
@returns 已鉴权的实时统计；网络和服务端错误向上传递，不显示过期数据为最新状态。
*/
export async function requestTimelineDate(command?: TimelineDateCommand): Promise<TimelineDateProgress> {
  const response = await fetch(`${getBaseUrl()}/admin/fork/timeline-date`, {
    method: command ? 'PUT' : 'GET',
    credentials: 'include',
    headers: command ? { 'Content-Type': 'application/json' } : undefined,
    body: command ? JSON.stringify({ command }) : undefined,
  });
  if (!response.ok) throw new Error(`Timeline date request failed: ${response.status}`);
  return response.json();
}
