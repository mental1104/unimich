<script lang="ts">
  import { shortcuts } from '#lib/actions/shortcut.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchFilter } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { pointModes } from '#lib/utils/portrait-patterns.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { t, type Translations } from 'svelte-i18n';
  import { snapshot } from '$app/navigation';
  import ExampleStage from './ExampleStage.svelte';
  import PortraitZoom from './PortraitZoom.svelte';
  import { openLayer, portraitLayer } from './portrait-history.ts';
  import { sampleQuery, type Stats } from './visual.ts';

  let {
    owner,
    stats,
    filters,
    refresh,
    searchLayout,
  }: {
    owner: string;
    stats: Stats;
    filters: ResearchFilter[];
    refresh: () => void;
    searchLayout: (key: string, lens?: string, range?: ResearchFilter) => string;
  } = $props();
  const label = (key: string) => $t(('photoStudy.' + key) as Translations);
  let lens = $state(''),
    range = $state<ResearchFilter>();
  const scope = $derived([...filters, ...(lens ? [{ field: 'lens', bucket: lens }] : []), ...(range ? [range] : [])]);
  function draw(avoid = '') {
    return { seed: crypto.getRandomValues(new Uint32Array(4)).join('-'), index: Math.random(), avoid };
  }
  let frame = $state<HTMLElement>();
  let scroll = $state<number>();
  let round = $state(draw());
  const opened = $derived(!!portraitLayer()?.review);
  let tab = $state('standings');
  snapshot({
    id: 'portrait-board-' + owner + JSON.stringify(filters),
    capture: () => $state.snapshot({ lens, range, round, tab, top: frame?.closest('.immich-scrollbar')?.scrollTop }),
    restore: (value) => {
      ({ lens, range, round, tab } = value);
      scroll = value.top;
    },
  });
  function summaryOptions(selected: ResearchFilter[]) {
    return {
      ...getResearchQuery(owner, {
        ...sampleQuery('portraitLayout', '', selected, true),
        filters: selected,
        evidence: false,
        portraitSummary: true,
        sort: 'random',
        seed: round.seed,
      }),
      staleTime: 30_000,
      gcTime: 30_000,
      retry: (attempt: number, error: Error) => attempt < 2 && error.message.endsWith('503'),
      retryDelay: 600,
    };
  }
  function warm(next: ResearchFilter) {
    if (next.bucket !== range?.bucket || next.field !== range?.field)
      void queryClient.prefetchQuery({
        ...summaryOptions([...filters, ...(lens ? [{ field: 'lens', bucket: lens }] : []), next]),
        retry: false,
      });
  }
  const summary = createQuery(
    () => summaryOptions(scope),
    () => queryClient,
  );
  const facets = $derived(summary.data?.facets ?? {});
  // 焦距直方图不受当前区间限制。只保留筛选控件，旧分组、数量和跳转不参与新查询。
  let zoomFacets = $state.raw<typeof facets>({});
  $effect(() => {
    if (summary.data) zoomFacets = summary.data.facets;
  });
  $effect(() => {
    if (scroll === undefined || summary.isPending || portraitLayer()?.detail) return;
    const container = frame?.closest('.immich-scrollbar');
    if (container) {
      container.scrollTop = scroll;
      scroll = undefined;
    }
  });
  function rows(field: string) {
    return (
      summary.data?.covers || lens || range
        ? Object.entries(facets[field] ?? {}).map(([bucket, total]) => ({ bucket, total }))
        : stats.groups(field)
    ).filter((r) => r.total > 0);
  }
  const layouts = $derived(rows('portraitLayout'));
  const zones = $derived(rows('portraitZone'));
  const lessons = $derived(rows('portraitLesson'));
  const patterns = $derived(rows('portraitPattern'));
  const joints = $derived(rows('portraitJoint'));
  // 先按位置抽取，再取该位置随机排序的首张，避免常见站位占满首屏。
  const candidates = $derived(layouts.filter((r) => r.bucket !== round.avoid));
  const current = $derived(candidates[Math.floor(round.index * candidates.length)] ?? layouts[0]);
  const bucket = $derived(current?.bucket ?? '');
  const cover = $derived(summary.data?.covers?.[bucket]);
  const query = $derived({
    ...sampleQuery('portraitLayout', bucket, scope, true),
    limit: 10,
    sort: 'random',
    seed: round.seed,
  });
  const tabs = $derived([
    'standings',
    ...(lessons.length > 0 ? ['reviewCases'] : []),
    ...pointModes
      .slice(1)
      .filter((m) => patterns.some((r) => m.keys.includes(r.bucket)))
      .map((m) => m.name),
    ...(zones.length > 0 ? ['grid', 'gold', 'heat'] : []),
  ]);
  const active = $derived(tabs.includes(tab) ? tab : 'standings');
  const cells = $derived(active === 'heat' ? 10 : 3);
  const grid = $derived(active === 'heat' || active === 'grid');
  const panel = $derived.by(() => {
    if (grid)
      return Array.from({ length: cells * cells }, (_, i) => ({
        bucket: active + i,
        total: zones.find((r) => r.bucket === active + i)?.total ?? 0,
        field: 'portraitZone',
      }));
    if (active === 'gold')
      return zones.filter((r) => /^(gold|cross)/.test(r.bucket)).map((r) => ({ ...r, field: 'portraitZone' }));
    if (active === 'reviewCases') return lessons.map((r) => ({ ...r, field: 'portraitLesson' }));
    if (active === 'standings')
      return [
        ...layouts.map((r) => ({ ...r, field: 'portraitLayout' })),
        ...zones.filter((r) => r.bucket.startsWith('far')).map((r) => ({ ...r, field: 'portraitZone' })),
        ...joints.map((r) => ({ ...r, field: 'portraitJoint' })),
      ];
    return patterns
      .filter((r) => pointModes.find((m) => m.name === active)?.keys.includes(r.bucket))
      .map((r) => ({ ...r, field: 'portraitPattern' }));
  });
  const peak = $derived(Math.max(1, ...panel.map((r) => r.total)));
  function destination(field: string, key: string) {
    if (field === 'portraitLesson' || range?.field === 'eqRange' || filters.some((f) => f.field === 'camera')) {
      return Route.photoSearch({
        ...sampleQuery(field, key, scope, true),
        x: field === 'portraitZone' ? 'portraitLayout' : field,
      });
    }
    return searchLayout(key, lens, range);
  }
  function another() {
    round = draw(bucket);
    tab = 'standings';
  }
</script>

<svelte:window
  use:shortcuts={opened && !portraitLayer()?.expanded && !portraitLayer()?.detail
    ? [{ shortcut: { key: 'Escape' }, onShortcut: () => history.back() }]
    : []}
/>
<PortraitZoom {warm} facets={zoomFacets} pending={summary.isPending} bind:lens bind:range />
<section bind:this={frame} class="overflow-hidden rounded-2xl bg-[#131518] text-zinc-100">
  {#if summary.isPending}<p role="status" class="flex items-center justify-center gap-3 p-6">
      <span class="size-4 rounded-full border-2 border-white/30 border-t-white motion-safe:animate-spin"></span>{$t(
        'loading',
      )}
    </p>
  {:else if summary.isError}<button type="button" class="p-10" onclick={() => summary.refetch()}>{$t('retry')}</button>
  {:else if !bucket}<p class="p-10">{$t('nothing_here_yet')}</p>
  {:else}
    {#if !opened && cover}
      {const url = $derived(getAssetMediaUrl({ id: cover.id, cacheKey: cover.version, size: AssetMediaSize.Preview }))}
      <button
        type="button"
        data-testid="portrait-cover"
        class="group relative block h-[clamp(300px,55dvh,720px)] w-full overflow-hidden bg-black"
        onclick={() => openLayer({ review: true })}
        aria-label={label('openCase')}
      >
        {#key cover.id}
          <img src={url} alt="" class="absolute inset-0 size-full scale-110 object-cover opacity-30 blur-3xl" />
          <img src={url} alt={label('layout_' + bucket)} class="relative size-full object-contain" />
        {/key}
        <span
          class="absolute right-4 bottom-4 rounded-full bg-white px-5 py-3 text-sm font-semibold text-zinc-900 shadow-lg group-hover:bg-indigo-100"
          >{label('openCase')} →</span
        >
      </button>
      <div class="flex items-center justify-between gap-2 px-5 py-4">
        <div class="flex flex-wrap items-baseline gap-x-3">
          <strong>{label('layout_' + bucket)}</strong>
          <a class="text-sm text-indigo-200 hover:underline" href={destination('portraitLayout', bucket)}
            >{label('sameLayout')} · {current.total} →</a
          >
        </div>
        <button
          data-testid="portrait-shuffle"
          type="button"
          class="shrink-0 rounded-full bg-white/10 px-4 py-2 text-sm hover:bg-white/20"
          onclick={another}>↻ {label('another')}</button
        >
      </div>
    {:else}
      <div class="flex flex-wrap items-center justify-between gap-2 px-4 pt-4 text-sm">
        {#if opened}
          <button type="button" class="rounded-full px-3 py-2 hover:bg-white/10" onclick={() => history.back()}
            >← {label('backCase')}</button
          >
        {/if}
        <a
          data-testid="portrait-search"
          href={destination('portraitLayout', bucket)}
          class="text-indigo-200 hover:underline">{label('layout_' + bucket)} · {current.total} →</a
        >
        <button type="button" class="rounded-full bg-white/10 px-4 py-2 hover:bg-white/20" onclick={another}
          >↻ {label('another')}</button
        >
      </div>
      <div class="grid grid-cols-1 items-start gap-5 p-3 lg:grid-cols-[minmax(0,1fr)_minmax(280px,34%)] lg:p-5">
        {#key JSON.stringify(query)}
          <ExampleStage
            {owner}
            {query}
            field="portraitLayout"
            {bucket}
            refresh={() => {
              refresh();
              void summary.refetch();
            }}
          />
        {/key}
        <div class="grid min-w-0 gap-3">
          <div class="flex flex-wrap items-baseline justify-between gap-2">
            <strong>{label('scopeStats')}</strong><span class="text-xs text-zinc-400">{label('openWall')}</span>
          </div>
          <div class="flex flex-wrap gap-1 text-sm">
            {#each tabs as id (id)}
              <button
                type="button"
                data-testid={'zone-' + id}
                aria-pressed={active === id}
                class="rounded-lg px-3 py-2 hover:bg-white/10 aria-pressed:bg-indigo-200 aria-pressed:text-zinc-900"
                onclick={() => (tab = id)}>{label(id)}</button
              >
            {/each}
          </div>
          <div
            class={'grid gap-1 ' + (grid ? (cells === 10 ? 'grid-cols-10' : 'grid-cols-3') : 'grid-cols-1')}
            data-testid="portrait-stats"
          >
            {#each panel as row, i (row.bucket)}
              {const name = $derived(
                grid
                  ? $t('photoStudy.coverCell', { values: { x: (i % cells) + 1, y: Math.floor(i / cells) + 1 } })
                  : label(active === 'reviewCases' ? row.bucket : 'layout_' + row.bucket),
              )}
              {#if row.total}
                <a
                  href={destination(row.field, row.bucket)}
                  data-testid={'layout-' + row.bucket}
                  title={name + ' · ' + row.total}
                  aria-label={name + ' · ' + row.total}
                  class={'relative overflow-hidden rounded-lg bg-white/5 hover:ring-1 hover:ring-indigo-200 ' +
                    (grid
                      ? 'grid aspect-square place-items-center text-xs'
                      : 'flex items-center justify-between gap-2 p-3 text-sm')}
                  class:ring-1={bucket === row.bucket}
                  class:ring-indigo-300={bucket === row.bucket}
                  style:background-color={grid
                    ? 'rgba(130,140,255,' + (0.1 + 0.65 * Math.sqrt(row.total / peak)) + ')'
                    : undefined}
                >
                  {#if !grid}<span
                      class="absolute inset-y-0 left-0 bg-indigo-300/15"
                      style:width={(100 * row.total) / peak + '%'}
                    ></span><span class="relative">{name}</span>{/if}
                  {#if active !== 'heat'}<strong class="relative tabular-nums">{row.total} {grid ? '' : '→'}</strong
                    >{/if}
                </a>
                {#if active === 'reviewCases'}<p class="mb-2 text-xs/5 text-zinc-300">
                    {label(row.bucket + 'Tip')}
                  </p>{/if}
              {:else}<span class="aspect-square rounded-lg bg-white/5"></span>{/if}
            {/each}
          </div>
          <p class="text-xs/5 text-zinc-400">
            {label(grid ? 'zoneHint' : active === 'gold' ? 'goldHint' : 'scopeHint')}
          </p>
        </div>
      </div>
    {/if}
  {/if}
</section>
