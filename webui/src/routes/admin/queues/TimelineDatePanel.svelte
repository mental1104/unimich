<script lang="ts">
  import {
    requestTimelineDate,
    type TimelineDateCommand,
    type TimelineDateProgress,
  } from '#lib/services/timeline-date.service.ts';
  import type { AssetResponseDto } from '@immich/sdk';
  import { onMount } from 'svelte';

  /** 日期叶子节点及详情共用相同实时统计；外层负责定位到有向图最右侧。 */
  let { asset }: { asset?: AssetResponseDto } = $props();
  let progress = $state<TimelineDateProgress>();
  let busy = $state(false);
  let stale = $state(false);
  let expanded = $state(false);
  const task = $derived(asset?.taskStatuses?.find((item) => item.taskName === 'timeline-date-freeze'));
  const labels: Record<string, string> = {
    queued: '等待中',
    running: '处理中',
    completed: '已完成',
    skipped: '已跳过',
    failed: '失败',
    paused: '已暂停',
    disabled: '已停用',
    idle: '空闲',
    unknown: '未检查',
  };

  /** @param command 可选的本节点管理命令。@returns 更新统计，失败时显式标记过期。 */
  async function refresh(command?: TimelineDateCommand): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      progress = await requestTimelineDate(command);
      stale = false;
    } catch {
      stale = true;
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void refresh();
    const timer = setInterval(() => void refresh(), 6000);
    return () => clearInterval(timer);
  });
</script>

<div class="absolute" style="left:1074px;top:400px;width:190px">
  <button
    type="button"
    aria-pressed={expanded}
    onclick={() => (expanded = !expanded)}
    class="flex h-[150px] w-full flex-col gap-2 rounded-xl border-2 border-immich-primary bg-white p-3 text-start shadow-sm dark:bg-immich-dark-gray"
  >
    <span class="text-sm font-semibold">日期固化</span>
    <span class="text-xs text-immich-primary"
      >{labels[asset ? (task?.status ?? 'unknown') : (progress?.state ?? 'unknown')]}</span
    >
    {#if asset}<span class="text-xs text-gray-600 dark:text-gray-300"
        >{task?.errorMessage ?? '保留拍摄日期，补齐缺失日期'}</span
      >
    {:else if progress}<span class="text-xs"
        >已写入 {progress.completed.toLocaleString()} · 跳过 {progress.skipped.toLocaleString()}</span
      >
      <span class="text-xs text-gray-600 dark:text-gray-300"
        >待处理 {progress.queued.toLocaleString()} · 失败 {progress.failed.toLocaleString()}</span
      >
    {/if}
    {#if stale}<span role="alert" class="text-xs text-red-600 dark:text-red-300">状态更新失败</span>{/if}
  </button>
  {#if expanded}
    <div
      class="absolute right-0 bottom-[160px] z-10 w-[310px] space-y-3 rounded-xl border border-gray-300 bg-white p-4 text-sm shadow-lg dark:border-gray-600 dark:bg-immich-dark-gray"
    >
      <p>缺少拍摄日期时固定首次入库日期；存量保留当前时间线，人工确认的日期优先。</p>
      <p class="text-gray-600 dark:text-gray-300">
        文件内嵌日期及来源，保留原片备份。只读目录、受保护的备份身份和未支持格式会显示失败，日期仍已登记。
      </p>
      {#if progress}<p>
          日期已登记 {progress.frozen.toLocaleString()} · 已检查 {(
            progress.completed +
            progress.skipped +
            progress.failed
          ).toLocaleString()} / {progress.total.toLocaleString()}
        </p>{/if}
      {#if !asset}
        <div class="flex flex-wrap gap-2">
          {#each [['start', '检查存量'], ['pause', '暂停'], ['resume', '继续'], ['retry', '重试失败']] as [command, label] (command)}
            <button
              type="button"
              disabled={busy || stale || !progress?.enabled}
              onclick={() => void refresh(command as TimelineDateCommand)}
              class="rounded-lg border border-gray-400 px-3 py-1 text-immich-primary disabled:opacity-40"
              >{label}</button
            >
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>
