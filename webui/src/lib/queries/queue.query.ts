import { QueueCommand, QueueName, getQueue, runQueueCommandLegacy, type QueueResponseDto } from '@immich/sdk';
import { mutationOptions } from '@tanstack/svelte-query';

export const scanAllLibrariesMutation = () =>
  mutationOptions({
    mutationFn: () =>
      runQueueCommandLegacy({ name: QueueName.Library, queueCommandDto: { command: QueueCommand.Start } }),
    meta: {
      success: { toast: { color: 'info', description: 'admin.refreshing_all_libraries' } },
      error: { toast: 'errors.unable_to_scan_libraries' },
    },
  });

/** 全量统计尚未返回时，先读取可独立显示的队列。元数据单项接口也会扫描全库，禁止重复请求。 */
export async function readInitialQueues(
  names: QueueName[],
  signal: AbortSignal,
  receive: (queue: QueueResponseDto) => void,
) {
  const remaining = names.filter((name) => name !== QueueName.MetadataExtraction);
  async function readNext() {
    while (!signal.aborted) {
      const name = remaining.shift();
      if (!name) return;
      const queue = await getQueue({ name }, { signal }).catch(() => undefined);
      // 单项权限或网络失败仍等全量响应，绝不补零。
      if (!signal.aborted && queue?.name === name) receive(queue);
    }
  }
  await Promise.all([readNext(), readNext(), readNext()]);
}
