<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { compareTagMedia } from '#lib/queries/tag-duplicates.query.ts';
  import { getRulesQuery } from '#lib/queries/tag-rules.query.ts';
  import { Route } from '#lib/route.ts';
  import { duplicateIndex, type Finding } from '#lib/utils/tag-duplicates.ts';
  import type { TagResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';

  let {
    tags,
    albums,
    failed,
    retry,
  }: { tags: TagResponseDto[]; albums?: SearchPreset[]; failed: boolean; retry: () => void } = $props();
  const rules = createQuery(
    () => ({ ...getRulesQuery(), refetchInterval: false }),
    () => queryClient,
  );
  const findings = $derived(duplicateIndex(tags, albums ?? [], rules.data ?? []).findings());
  const groups = ['仅用标签', '仅限类型', '标签相近', '跨类同名或近义', '相簿相近', '富化规则'];
  let group = $state('全部'),
    search = $state('');
  const filtered = $derived(
    findings.filter(
      (f) =>
        (group === '全部' || f.group === group) &&
        [f.title, f.tag?.value, f.reason].join(' ').toLowerCase().includes(search.trim().toLowerCase()),
    ),
  );
  let checked = $state.raw<Finding>();
  let result = $state('');
  let controller: AbortController | undefined;
  onDestroy(() => controller?.abort());
  async function compare(f: Finding) {
    if (!f.tag || !f.album || !f.media) return;
    controller?.abort();
    const request = new AbortController();
    controller = request;
    checked = f;
    result = '正在核对…';
    try {
      const { total, subset } = await compareTagMedia(f.tag.id, f.album.conditions, request.signal);
      if (request.signal.aborted) return;
      result =
        total === 0
          ? '当前均为空，无法判断。'
          : total === subset
            ? '按当前时间线筛选，两者均为 ' + total + ' 项。'
            : '标签 ' + total + ' 项，相簿 ' + subset + ' 项，相差 ' + (total - subset) + ' 项。';
    } catch {
      if (!request.signal.aborted) result = '核对失败，请重试。';
    }
  }
</script>

<div class="py-5">
  <h2 class="text-lg font-semibold">重复与冗余</h2>
  <p class="mt-1 opacity-75">按名称和条件列出可能重复的项目。仅供核对，不会更改标签、规则或相簿。</p>
  <div class="my-4 flex flex-wrap gap-2">
    {#each ['全部', ...groups] as label (label)}
      <button
        type="button"
        class="rounded-full px-3 py-1.5 {group === label ? 'bg-primary/10 text-primary' : 'bg-current/5'}"
        aria-pressed={group === label}
        onclick={() => (group = label)}
        >{label} {label === '全部' ? findings.length : findings.filter((f) => f.group === label).length}</button
      >
    {/each}
  </div>
  <input
    class="mb-2 w-full rounded-lg bg-current/5 px-3 py-2.5"
    type="search"
    aria-label="搜索重复项"
    placeholder="搜索名称或完整路径"
    bind:value={search}
  />
  {#if failed || rules.isError}<button
      class="my-2 text-primary"
      type="button"
      onclick={() => {
        retry();
        void rules.refetch();
      }}>部分检查不可用，点击重试</button
    >{/if}
  {#each filtered as f (f)}
    <section class="flex flex-wrap items-center justify-between gap-3 border-b border-current/10 py-3">
      <div class="min-w-0 flex-[1_1_16rem] wrap-break-word">
        <span class="text-xs text-primary">{f.group}</span>
        <h3 class="font-medium">{f.title}</h3>
        {#if f.tag && f.group !== '标签相近'}<p class="text-xs opacity-70">{f.tag.value}</p>{/if}
        <p class="mt-1 opacity-75">{f.reason}</p>
        {#if checked === f}<p role="status" class="mt-1 text-primary">{result}</p>{/if}
      </div>
      <div class="flex flex-wrap gap-3 text-primary">
        {#if f.media}<button type="button" onclick={() => compare(f)}>核对数量</button>{/if}
        {#if f.otherTag && f.tag}
          <a href={Route.tags({ path: f.tag.value })} target="_blank" rel="noopener">标签一</a><a
            href={Route.tags({ path: f.otherTag.value })}
            target="_blank"
            rel="noopener">标签二</a
          >
        {:else if f.tag}<a href={Route.tags({ path: f.tag.value })} target="_blank" rel="noopener">查看标签</a>{/if}
        {#if f.otherAlbum && f.album}<a
            href={Route.savedSearches({ ruleId: f.album.id })}
            target="_blank"
            rel="noopener">相簿一</a
          ><a href={Route.savedSearches({ ruleId: f.otherAlbum.id })} target="_blank" rel="noopener">相簿二</a>
        {:else if f.album}<a href={Route.savedSearches({ ruleId: f.album.id })} target="_blank" rel="noopener"
            >查看相簿</a
          >{/if}
      </div>
    </section>
  {:else}<p class="py-8 text-center opacity-70">
      {failed || rules.isError ? '仅显示已完成的检查' : !albums || rules.isPending ? '正在检查…' : '暂无符合条件的项目'}
    </p>{/each}
</div>
