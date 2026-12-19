<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
  import { getRulesQuery } from '#lib/queries/tag-rules.query.ts';
  import { getTagUsageQuery } from '#lib/queries/tag-usage.query.ts';
  import { Route } from '#lib/route.ts';
  import { tagCatalog } from '#lib/utils/tag-catalog.ts';
  import type { TagResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiAutoFix, mdiChevronDown, mdiMagnify, mdiPencilOutline, mdiTagOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import TagDiscovery from './TagDiscovery.svelte';
  import TagDuplicates from './TagDuplicates.svelte';
  import TagOrigin from './TagOrigin.svelte';
  import TagRules from './TagRules.svelte';

  let { tags, edit }: { tags: TagResponseDto[]; edit: (path: string) => void } = $props();
  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  const usage = createQuery(getTagUsageQuery, () => queryClient);
  const rules = createQuery(
    () => ({ ...getRulesQuery(), refetchInterval: false }),
    () => queryClient,
  );
  const incubated = $derived((rules.data ?? []).filter((r) => r.dagNode === 'enrichment' && r.matches > 0));
  const targets = $derived(new Set(incubated.map((r) => r.tagId)));
  const labels: Record<string, string> = {
    manual: '手动添加',
    api: 'API',
    rule: '自动流程',
    unknown: '来源未知',
    model: '模型',
    import: '外部导入',
    enrichment: '富化规则',
    dag: 'DAG 孵化',
    clip: 'CLIP',
    filename: '文件名规则',
  };
  let query = $state(''),
    group = $state(''),
    source = $state(''),
    tab = $state('all'),
    order = $state('count');
  let category = $state('');
  let expanded = $state('');
  const rows = $derived(tagCatalog(tags, catalog.data, usage.data));
  const categories = $derived(
    [...new Set(rows.filter((r) => r.parent).map((r) => r.parent.split('/', 1)[0]))].sort((a, b) =>
      a.localeCompare(b, 'zh'),
    ),
  );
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
          (!category || r.tag.value === category || r.tag.value.startsWith(category + '/')) &&
          (!group || r.groups.includes(group)) &&
          (source === 'dag' ? targets.has(r.tag.id) : !source || r.sources.some((s) => s.source === source)) &&
          (tab === 'all' || (catalog.isSuccess && (tab === 'linked' ? r.refs.length > 0 : r.refs.length === 0))),
      )
      .sort(
        (a, b) =>
          (order === 'count'
            ? b.total - a.total
            : order === 'recent'
              ? b.tag.createdAt.localeCompare(a.tag.createdAt)
              : 0) ||
          a.name.localeCompare(b.name, 'zh') ||
          a.tag.value.localeCompare(b.tag.value, 'zh'),
      ),
  );
  const enrichedMatches = $derived(
    incubated.filter(
      (r) =>
        (!source || source === 'enrichment') &&
        [r.name, tags.find((t) => t.id === r.tagId)?.value].join(' ').toLowerCase().includes(needle),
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
    ['auto', '自动识别 · DAG', usage.isSuccess ? concepts.length + incubated.length : '—'],
    ['discovery', 'DAG 发现', ''],
    ['duplicates', '重复与冗余', ''],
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
          category = '';
          expanded = '';
        }}>{title} <span class="ml-1 text-xs tabular-nums">{count}</span></button
      >
    {/each}
  </div>
  {#if tab === 'discovery'}<TagDiscovery />{:else if tab === 'duplicates'}<TagDuplicates
      {tags}
      albums={catalog.data?.presets}
      failed={catalog.isError}
      retry={() => void catalog.refetch()}
    />{:else if tab === 'rules'}<TagRules {tags} />{:else}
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
        {#if categories.length}<select aria-label="标签分类" bind:value={category}
            ><option value="">全部分类</option>{#each categories as c (c)}<option value={c}>{c}</option>{/each}</select
          >{/if}
        <select aria-label="智能相簿分组" bind:value={group}
          ><option value="">相簿分组</option>{#each groups as g (g)}<option value={g}>{g}</option>{/each}</select
        >
      {/if}
      <select aria-label="标签来源" bind:value={source}
        ><option value="">全部来源</option
        >{#each automatic ? ['clip', 'filename', 'enrichment'] : ['dag', 'manual', 'unknown', 'api', 'rule', 'model', 'import'] as key (key)}<option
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
    {#if automatic}<p class="mb-3 text-xs opacity-70">语义识别只展示本人时间线中未经人工干预的正式命中。</p>{/if}
    {#if query || group || source || category}<div class="my-3 flex items-center gap-4">
        <span>匹配 {automatic ? matches.length + enrichedMatches.length : filtered.length} 项</span><button
          class="text-primary"
          type="button"
          onclick={() => {
            query = '';
            group = '';
            category = '';
            expanded = '';
            source = '';
          }}>清除筛选</button
        >
      </div>{/if}
    {#if automatic}
      <p class="mb-3 opacity-75">DAG 孵化的标签按来源分别显示，素材可能重叠，和手动标注分开统计。</p>
      {#if rules.isError}<button type="button" onclick={() => rules.refetch()}>富化结果读取失败，点击重试</button>{/if}
      <div class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {#each enrichedMatches as rule (rule.id)}
          <button
            type="button"
            class="flex flex-wrap items-center gap-3 rounded-xl border border-current/10 p-4 text-left hover:bg-primary/5"
            onclick={() => {
              tab = 'rules';
              source = '';
              query = '';
            }}
            ><TagOrigin />{tags.find((t) => t.id === rule.tagId)?.name}<span class="ml-auto text-xs"
              >富化 · {rule.name}</span
            ><strong>{rule.matches}</strong></button
          >
        {/each}
        {#each matches as item (item.source + item.id)}
          <a
            class="flex flex-wrap items-center gap-3 rounded-xl border border-current/10 p-4 hover:bg-primary/5"
            href={Route.search({ query: item.concept })}
            >{#if item.dagNode === 'semantic'}<TagOrigin />{/if}<Icon
              icon={mdiAutoFix}
              size="18"
              class="text-primary"
            />{item.concept}<span class="ml-auto text-xs opacity-70">{labels[item.source] ?? item.source}</span><strong
              >{item.count}</strong
            ></a
          >
        {:else}{#if enrichedMatches.length === 0}<p>
              {usage.isPending ? '正在加载…' : usage.isError ? '无法读取识别结果' : '没有匹配的识别词'}
            </p>{/if}{/each}
      </div>
    {:else}
      <div class="tag-row text-xs opacity-70">
        <span>标签名称</span><span class="text-right" title="本人时间线中直接关联的素材">素材</span><span
          class="text-right">智能相簿</span
        ><span></span>
      </div>
      {#each filtered as row (row.tag.id)}
        {const open = $derived(expanded === row.tag.id)}
        <div class="border-b border-current/10">
          <div class="tag-row hover:bg-primary/5">
            <a
              class="flex min-w-0 items-center gap-2 font-medium hover:text-primary"
              title={row.tag.value}
              href={Route.tags({ path: row.tag.value })}
            >
              <span class="shrink-0" style:color={row.tag.color ?? 'var(--color-primary)'}
                ><Icon icon={mdiTagOutline} size="18" /></span
              >
              <span class="min-w-0 wrap-break-word"
                ><span>{row.name}</span>
                {#if targets.has(row.tag.id) || row.sources.some((s) => s.source === 'manual')}<span
                    class="mt-1 flex flex-wrap gap-1"
                  >
                    {#if targets.has(row.tag.id)}<TagOrigin />{/if}
                    {#if row.sources.some((s) => s.source === 'manual')}<TagOrigin manual />{/if}
                  </span>{/if}{#if row.duplicate && row.parent}<span class="block text-xs font-normal opacity-65"
                    >{row.parent}</span
                  >{/if}</span
              ></a
            >
            <span class="text-right font-medium tabular-nums">{usage.isSuccess ? row.total.toLocaleString() : '—'}</span
            >
            <span class="text-right tabular-nums opacity-75">{catalog.isSuccess ? row.refs.length : '—'}</span>
            <button
              class="flex items-center justify-end gap-1 rounded-lg py-2 text-primary hover:bg-primary/10"
              type="button"
              aria-expanded={open}
              aria-label={'详情 ' + row.tag.value}
              onclick={() => (expanded = open ? '' : row.tag.id)}
              >{open ? '收起' : '详情'}<span class:rotate-180={open}><Icon icon={mdiChevronDown} size="16" /></span
              ></button
            >
          </div>
          {#if open}
            <div class="mb-2 grid gap-3 rounded-xl bg-current/5 px-4 py-3 text-sm">
              <div class="flex items-center gap-3">
                <span class="break-all">{row.tag.value}</span>
                <button
                  type="button"
                  class="ml-auto flex shrink-0 items-center gap-1 text-primary"
                  aria-label={'编辑 ' + row.tag.value}
                  onclick={() => edit(row.tag.value)}><Icon icon={mdiPencilOutline} size="16" />编辑</button
                >
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <span class="opacity-70">智能相簿</span>
                {#each row.refs as ref (ref.id)}
                  <a
                    class="rounded-lg bg-primary/10 px-2 py-1 text-primary hover:underline"
                    href={Route.savedSearches({ ruleId: ref.id })}
                    >{catalog.data?.folders.find((f) => f.id === ref.folderId)?.name ?? '未分组'} · {ref.name}</a
                  >
                {:else}{catalog.isSuccess ? '未被引用' : '—'}{/each}
              </div>
              <div class="flex flex-wrap gap-x-4 gap-y-1">
                <span class="opacity-70">时间线直接关联</span>
                {#each incubated.filter((r) => r.tagId === row.tag.id) as rule (rule.id)}<span
                    >DAG 孵化 · {rule.name} {rule.matches}（另计）</span
                  >{/each}
                {#each row.sources as item (item.source)}<span
                    >{labels[item.source] ?? item.source} {item.count.toLocaleString()}</span
                  >{:else}{usage.isSuccess ? '无' : '—'}{/each}
              </div>
            </div>
          {/if}
        </div>
      {:else}<p class="py-8 text-center opacity-70">
          {catalog.isPending || usage.isPending ? '正在加载…' : '没有符合条件的标签'}
        </p>{/each}
    {/if}
  {/if}
</div>

<style>
  .tag-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) clamp(3.5rem, 12vw, 8rem) clamp(4rem, 12vw, 8rem) 4rem;
    align-items: center;
    column-gap: clamp(0.25rem, 2vw, 1.5rem);
    padding: 0.4rem 0.5rem;
  }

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
