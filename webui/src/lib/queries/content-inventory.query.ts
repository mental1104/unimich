import { getBaseUrl } from '@immich/sdk';
import { mutationOptions, queryOptions } from '@tanstack/svelte-query';
import { queryClient } from '#lib/queries/client.ts';

/** 独立 Fork 管理回执；所有计数来自数据库或 BullMQ，不根据浏览器本地任务推断完成。 */
export interface ContentInventoryProgress {
  total: number;
  ready: number;
  failed: number;
  pending: number;
  offline: number;
  sealed: boolean;
  failures: { assetId: string; code: string }[];
  gateRequested: boolean;
  gateReady: boolean;
  queue: {
    workerOnline: boolean;
    paused: boolean;
    runId: string;
    counts: Record<string, number>;
    jobs: {
      id: string;
      phase: string;
      state: string;
      progress: { Summary?: { Scanned: number; Verified: number; Failed: number }; ElapsedMS?: number } | null;
      failure?: string;
      attempts: number;
      queuedAt: number;
      startedAt: number;
      finishedAt: number;
    }[];
  };
}

/** 管理员显式命令；retry 必须传入原失败 jobId，不支持清队列或跳过异常。 */
export interface ContentInventoryCommand {
  command: 'start' | 'pause' | 'resume' | 'retry';
  jobId?: string;
}

export const contentInventoryKey = ['fork', 'content-inventory'] as const;

/** 读取或控制回填；signal 取消本次请求，失败抛错，保留页面上一次已知状态。 */
async function requestContentInventory(
  signal?: AbortSignal,
  command?: ContentInventoryCommand,
): Promise<ContentInventoryProgress> {
  const response = await fetch(`${getBaseUrl()}/admin/fork/content-inventory`, {
    method: command ? 'PUT' : 'GET',
    credentials: 'include',
    signal,
    headers: command ? { 'Content-Type': 'application/json' } : undefined,
    body: command ? JSON.stringify(command) : undefined,
  });
  if (!response.ok) {
    throw new Error(`Content inventory request failed: ${response.status}`);
  }
  return response.json();
}

/** 五秒刷新真实进度；切换页面后交由查询客户端取消，不在浏览器继续启动后台扫描。 */
export const getContentInventoryQuery = () =>
  queryOptions({
    queryKey: contentInventoryKey,
    queryFn: ({ signal }) => requestContentInventory(signal),
    refetchInterval: 5000,
  });

/** 控制成功后立即替换同一查询的回执；失败由页面显示，不能把过期状态当成最新进度。 */
export const contentInventoryMutation = () =>
  mutationOptions({
    mutationFn: (command: ContentInventoryCommand) => requestContentInventory(undefined, command),
    onSuccess: (data) => queryClient.setQueryData(contentInventoryKey, data),
    meta: { error: { toast: false as const } },
  });
