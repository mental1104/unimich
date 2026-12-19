<script lang="ts">
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getBaseUrl } from '@immich/sdk';
  import { onDestroy } from 'svelte';
  import TagOrigin from './TagOrigin.svelte';

  type Report = {
    dagNode: string;
    model: string;
    scanned: number;
    duplicates: number;
    unchecked: number;
    candidates: { name: string; days: number; similarity: number; samples: string[] }[];
  };
  let report = $state.raw<Report>();
  let busy = $state(false),
    failed = $state(false);
  let task: AbortController | undefined;
  onDestroy(() => task?.abort());
  async function discover() {
    if (busy) return;
    task = new AbortController();
    busy = true;
    failed = false;
    report = undefined;
    try {
      const response = await fetch(getBaseUrl() + '/fork/tags/discover', {
        method: 'POST',
        credentials: 'include',
        cache: 'no-store',
        signal: task.signal,
      });
      if (!response.ok) throw new Error('Discovery failed');
      report = await response.json();
    } catch {
      failed = true;
    } finally {
      busy = false;
    }
  }
</script>

<section class="py-5">
  <h2 class="text-lg font-semibold">发现新标签</h2>
  <p class="my-2 opacity-80">
    从本人时间线最多 8,192
    张已识别图片中寻找跨日期重复出现的视觉组合，按名称和样片重合度去重。候选仅供查看，不会打标或改变相簿。
  </p>
  <button
    class="my-2 rounded-lg bg-primary px-4 py-2 text-white disabled:opacity-60"
    type="button"
    disabled={busy}
    onclick={discover}>{busy ? '正在分析…' : report ? '重新发现' : '开始发现'}</button
  >
  {#if failed}<p role="alert">分析未完成，请稍后重试。</p>{/if}
  {#if report}
    <p role="status" class="my-3">
      标签富化 · {report.model} · 分析 {report.scanned} 张多特征图片，排除 {report.duplicates} 个重复候选，发现 {report
        .candidates.length} 个新组合。
    </p>
    {#if report.unchecked}<p class="my-2 text-amber-700 dark:text-amber-300">
        有 {report.unchecked} 个智能相簿仅核对了名称，可能仍有重复。
      </p>{/if}
    <div class="grid gap-4 lg:grid-cols-2">
      {#each report.candidates as item (item.name)}
        <article class="rounded-xl border border-current/10 p-4">
          <div class="flex flex-wrap items-center gap-2">
            <TagOrigin />
            <h3 class="text-base font-semibold">{item.name}</h3>
            <span class="text-xs opacity-70">候选</span>
          </div>
          <p class="my-2 opacity-75">{item.days} 个拍摄日 · 每日一张 · 与代表图平均相似度 {item.similarity}%</p>
          <div class="grid grid-cols-4 gap-1">
            {#each item.samples as id (id)}
              <a href={Route.viewAsset({ id })} target="_blank" rel="noopener"
                ><img
                  class="aspect-square w-full rounded-lg object-cover"
                  loading="lazy"
                  src={getAssetMediaUrl({ id, size: AssetMediaSize.Thumbnail })}
                  alt={'查看样片 ' + item.name}
                /></a
              >
            {/each}
          </div>
        </article>
      {:else}<p>暂无足够证据支持的新组合。</p>{/each}
    </div>
  {/if}
</section>
