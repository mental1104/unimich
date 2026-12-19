<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
  import { getTagUsageQuery } from '#lib/queries/tag-usage.query.ts';
  import { Route } from '#lib/route.ts';
  import { tagCatalog } from '#lib/utils/tag-catalog.ts';
  import type { TagResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiAutoFix, mdiMagnify, mdiPencilOutline, mdiTagOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import TagRules from './TagRules.svelte';

  let { tags, edit }: { tags: TagResponseDto[]; edit: (path: string) => void } = $props();
  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  const usage = createQuery(getTagUsageQuery, () => queryClient);
  const labels: Record<string, string> = {
    manual: '手动添加',
    api: 'API',
    rule: '自动流程',
    unknown: '来源未知',
    model: '模型',
    import: '外部导入',
    clip: 'CLIP',
    filename: '文件名规则',
  };
  let query = $state(''),
    group = $state(''),
    source = $state(''),
    tab = $state('all'),
    order = $state('count');
  const rows = $derived(tagCatalog(tags, catalog.data, usage.data));
  const concepts = $derived((usage.data ?? []).filter((s) => s.concept));
  const groups = $derived([...new Set(rows.flatMap((r) => r.groups))].sort((a, b) => a.localeCompare(b, 'zh')));
  const needle = $derived(query.trim().toLowerCase());
  const linked = $derived(rows.filter((r) => r.refs.length).length);
  const automatic = $derived(tab === 'auto');
  const filtered = $derived(
    rows
      .filter(
        (r) =>
          r.search.includes(needle) &&
          (!group || r.groups.includes(group)) &&
          (!source || r.sources.some((s) => s.source === source)) &&
          (tab === 'all' || (catalog.isSuccess && (tab === 'linked' ? r.refs.length > 0 : r.refs.length === 0))),
      )
      .sort(
        (a, b) =>
          (order === 'count'
            ? b.total - a.total
            : order === 'recent'
              ? b.tag.createdAt.localeCompare(a.tag.createdAt)
              : 0) || a.tag.value.localeCompare(b.tag.value, 'zh'),
      ),
  );
  const matches = $derived(
    concepts
      .filter((s) => s.concept?.toLowerCase().includes(needle) && (!source || s.source === source))
      .sort((a, b) => b.count - a.count),
  );
  const tabs = $derived([
    ['all', '全部标签', tags.length],
    ['linked', '智能相簿引用', catalog.isSuccess ? linked : '—'],
    ['free', '未被引用', catalog.isSuccess ? tags.length - linked : '—'],
    ['auto', '自动识别', usage.isSuccess ? concepts.length : '—'],
    ['rules', '富化规则', ''],
  ] as const);
</script>

<div class="mx-auto max-w-6xl px-3 pb-16 text-sm dark:text-gray-100">
  <div class="flex flex-wrap gap-x-5 border-b border-current/10">
    {#each tabs as [id, title, count] (id)}
      <button
        type="button"
        class="border-b-2 py-3 font-medium {tab === id
          ? 'border-primary text-primary'
          : 'border-transparent opacity-70'}"
        aria-pressed={tab === id}
        onclick={() => {
          tab = id;
          source = '';
          group = '';
        }}>{title} <span class="ml-1 text-xs tabular-nums">{count}</span></button
      >
    {/each}
  </div>
  {#if tab === 'rules'}<TagRules {tags} />{:else}
    <div class="my-4 flex flex-wrap gap-2">
      <label class="flex min-w-48 flex-1 items-center gap-2 rounded-xl bg-current/5 px-3"
        ><Icon icon={mdiMagnify} size="19" /><input
          class="w-full bg-transparent py-2.5"
          type="search"
          aria-label="搜索标签"
          placeholder={automatic ? '搜索识别词' : '搜索标签、智能相簿或分组'}
          bind:value={query}
        /></label
      >
      {#if !automatic}
        <select aria-label="智能相簿分组" bind:value={group}
          ><option value="">全部分组</option>{#each groups as g (g)}<option value={g}>{g}</option>{/each}</select
        >
      {/if}
      <select aria-label="标签来源" bind:value={source}
        ><option value="">全部来源</option
        >{#each automatic ? ['clip', 'filename'] : ['manual', 'unknown', 'api', 'rule', 'model', 'import'] as key (key)}<option
            value={key}>{labels[key]}</option
          >{/each}</select
      >
      {#if !automatic}<select aria-label="排序" bind:value={order}
          ><option value="count">素材最多</option><option value="recent">最近创建</option><option value="name"
            >名称排序</option
          ></select
        >{/if}
    </div>
    {#if usage.isError || catalog.isError}
      <button
        type="button"
        class="mb-3 text-primary"
        onclick={() => {
          void usage.refetch();
          void catalog.refetch();
        }}>部分统计不可用，点击重试</button
      >
    {/if}
    <p class="mb-3 text-xs opacity-70">
      {automatic
        ? '仅统计本人时间线中未经人工干预的正式命中。点击查看综合搜索结果。'
        : '仅统计本人时间线直接关联的素材。分组来自智能相簿，未被引用的标签仍可能关联素材。'}
    </p>
    {#if query || group || source}<div class="my-3 flex items-center gap-4">
        <span>匹配 {automatic ? matches.length : filtered.length} 项</span><button
          class="text-primary"
          type="button"
          onclick={() => {
            query = '';
            group = '';
            source = '';
          }}>清除筛选</button
        >
      </div>{/if}
    {#if automatic}
      <div class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {#each matches as item (item.source + item.id)}
          <a
            class="flex items-center gap-3 rounded-xl border border-current/10 p-4 hover:bg-primary/5"
            href={Route.search({ query: item.concept })}
            ><Icon icon={mdiAutoFix} size="18" class="text-primary" />{item.concept}<span
              class="ml-auto text-xs opacity-70">{labels[item.source] ?? item.source}</span
            ><strong>{item.count}</strong></a
          >
        {:else}<p>{usage.isPending ? '正在加载…' : usage.isError ? '无法读取识别结果' : '没有匹配的识别词'}</p>{/each}
      </div>
    {:else}
      {#each filtered as row (row.tag.id)}
        <div
          class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-3 gap-y-1 border-b border-current/10 px-2 py-3 hover:bg-primary/5 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_9rem_2rem]"
        >
          <a class="flex items-center gap-2 font-medium hover:text-primary" href={Route.tags({ path: row.tag.value })}
            ><span style:color={row.tag.color ?? 'var(--color-primary)'}><Icon icon={mdiTagOutline} size="19" /></span
            ><span class="break-all">{row.tag.value}</span></a
          >
          <div class="col-span-3 row-start-2 flex flex-wrap gap-1 text-xs md:col-span-1 md:row-start-auto">
            {#each row.refs as ref (ref.id)}
              <a
                class="rounded-lg bg-primary/10 px-2 py-1 text-primary hover:underline"
                href={Route.savedSearches({ ruleId: ref.id })}
                >{catalog.data?.folders.find((f) => f.id === ref.folderId)?.name ?? '未分组'} · {ref.name}</a
              >
            {:else}<span class="opacity-60">{catalog.isSuccess ? '无智能相簿引用' : '—'}</span>{/each}
          </div>
          <div class="text-right tabular-nums">
            {#each row.sources as item (item.source)}<div>
                <span class="mr-2 text-xs opacity-65">{labels[item.source] ?? item.source}</span><strong
                  >{item.count.toLocaleString()}</strong
                >
              </div>{:else}{usage.isSuccess ? '0' : '—'}{/each}
          </div>
          <button
            type="button"
            class="rounded-full p-2 hover:bg-primary/10"
            aria-label={'编辑 ' + row.tag.value}
            onclick={() => edit(row.tag.value)}><Icon icon={mdiPencilOutline} size="17" /></button
          >
        </div>
      {:else}<p class="py-8 text-center opacity-70">
          {catalog.isPending || usage.isPending ? '正在加载…' : '没有符合条件的标签'}
        </p>{/each}
    {/if}
  {/if}
</div>

<style>
  select {
    border: 1px solid color-mix(in srgb, currentColor 16%, transparent);
    border-radius: 12px;
    padding: 8px 12px;
    background: transparent;
    max-width: 100%;
  }
  option {
    color: CanvasText;
    background: Canvas;
  }
</style>
