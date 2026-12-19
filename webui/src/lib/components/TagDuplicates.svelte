<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { setSmartHidden, smartVisibility } from '#lib/queries/smart-visibility.query.ts';
  import { compareTagMedia } from '#lib/queries/tag-duplicates.query.ts';
  import { getRulesQuery } from '#lib/queries/tag-rules.query.ts';
  import { Route } from '#lib/route.ts';
  import { duplicateIndex, type Finding } from '#lib/utils/tag-duplicates.ts';
  import type { TagResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';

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
  const visibility = smartVisibility();
  let restoring = $state(false),
    busy = $state(false),
    notice = $state('');
  const selected = new SvelteSet<string>();
  const byId = $derived(new Map(albums?.map((a) => [a.id, a])));
  const hidden = $derived((albums ?? []).filter((a) => visibility.data?.[a.id] === 'true'));
  const candidates = $derived(new Set(filtered.flatMap((f) => [f.album?.id, f.otherAlbum?.id])));
  const available = $derived(
    restoring
      ? hidden.filter((a) => a.name.toLowerCase().includes(search.trim().toLowerCase()))
      : (albums ?? []).filter(
          (a) => candidates.has(a.id) && a.countsAsOrganized !== false && visibility.data?.[a.id] !== 'true',
        ),
  );
  const chosen = $derived(available.filter((a) => selected.has(a.id)));
  function reset() {
    selected.clear();
    notice = '';
  }
  async function save() {
    const batch = chosen;
    const action = restoring ? '恢复展示' : '隐藏展示';
    if (
      batch.length === 0 ||
      busy ||
      !confirm(
        action +
          ' ' +
          batch.length +
          ' 个智能相簿？\n只改变我的列表和侧栏，保留整理规则和共享。\n\n' +
          batch.map((a) => a.name + (a.sharedAlbumId ? '（已关联共享）' : '')).join('\n'),
      )
    )
      return;
    busy = true;
    try {
      await setSmartHidden(
        batch.map((a) => a.id),
        !restoring,
      );
      selected.clear();
      notice = '已' + action + ' ' + batch.length + ' 个智能相簿';
    } catch {
      notice = '保存失败，已保留选择，请重试。';
    } finally {
      busy = false;
    }
  }
</script>

{#snippet pick(id: string)}
  {const album = $derived(byId.get(id))}
  {#if album}
    {#if !restoring && visibility.data?.[id] === 'true'}<span class="text-xs opacity-70">{album.name} · 已隐藏</span>
    {:else if !restoring && album.countsAsOrganized === false}<span class="text-xs opacity-70"
        >{album.name} · 未参与整理，跳过</span
      >
    {:else}
      <label class="inline-flex cursor-pointer items-center gap-2 rounded-lg bg-primary/5 px-3 py-2">
        <input
          type="checkbox"
          disabled={busy || !visibility.isSuccess}
          checked={selected.has(id)}
          onchange={(e) => {
            if (e.currentTarget.checked) selected.add(id);
            else selected.delete(id);
            notice = '';
          }}
        />
        {album.name}</label
      >
    {/if}
  {/if}
{/snippet}

<div class="py-5">
  <h2 class="text-lg font-semibold">重复与冗余</h2>
  <p class="mt-1 opacity-75">
    按名称和条件列出可能重复的项目。勾选智能相簿后可从我的相簿列表和侧栏隐藏，继续参与整理，待整理数量和共享不变。
  </p>
  {#if !restoring}
    <div class="my-4 flex flex-wrap gap-2">
      {#each ['全部', ...groups] as label (label)}
        <button
          type="button"
          class="rounded-full px-3 py-1.5 {group === label ? 'bg-primary/10 text-primary' : 'bg-current/5'}"
          aria-pressed={group === label}
          disabled={busy}
          onclick={() => {
            reset();
            group = label;
          }}>{label} {label === '全部' ? findings.length : findings.filter((f) => f.group === label).length}</button
        >
      {/each}
    </div>
  {/if}<input
    disabled={busy}
    oninput={reset}
    class="mb-2 w-full rounded-lg bg-current/5 px-3 py-2.5"
    type="search"
    aria-label="搜索重复项"
    placeholder={restoring ? '搜索隐藏相簿' : '搜索名称或完整路径'}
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
  <div class="my-3 flex flex-wrap items-center gap-3 rounded-xl bg-current/5 p-3">
    <button
      type="button"
      class="text-primary"
      disabled={busy}
      onclick={() => {
        restoring = !restoring;
        reset();
        search = '';
        group = '全部';
      }}>{restoring ? '返回重复项' : '已隐藏 ' + hidden.length}</button
    >
    {#if visibility.isError}<button type="button" onclick={() => visibility.refetch()}
        >展示设置加载失败，点击重试</button
      >
    {:else}
      <button
        type="button"
        class="rounded-lg bg-primary px-4 py-2 text-white disabled:opacity-50"
        disabled={busy || chosen.length === 0 || !visibility.isSuccess}
        onclick={save}>{restoring ? '批量恢复' : '批量隐藏'}（{chosen.length}）</button
      >
      {#if chosen.length}<button type="button" disabled={busy} onclick={reset}>清空选择</button>{/if}
      {#if notice}<span role="status">{notice}</span>{/if}
    {/if}
  </div>
  {#if restoring}
    {#each available as album (album.id)}
      <div class="flex items-center justify-between gap-3 border-b border-current/10 py-3">
        {@render pick(album.id)}
        <a class="text-primary" href={Route.savedSearches({ ruleId: album.id })}>查看相簿</a>
      </div>
    {:else}<p>暂无符合条件的隐藏相簿</p>{/each}
  {:else}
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
          {#if f.album}{@render pick(f.album.id)}{/if}{#if f.otherAlbum}{@render pick(
              f.otherAlbum.id,
            )}{/if}{#if f.media}<button type="button" onclick={() => compare(f)}>核对数量</button>{/if}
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
        {failed || rules.isError
          ? '仅显示已完成的检查'
          : !albums || rules.isPending
            ? '正在检查…'
            : '暂无符合条件的项目'}
      </p>{/each}
  {/if}
</div>
