<script lang="ts">
  import FramingDialog from '#lib/components/asset-viewer/FramingDialog.svelte';
  import FramingPair from '#lib/components/asset-viewer/FramingPair.svelte';
  import {
    portraitAnchors,
    portraitRules,
    rankPortraits,
    type PortraitAnchor,
    type PortraitRule,
  } from '#lib/components/asset-viewer/portrait-ranking.ts';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import type { FramingEntry } from '#lib/queries/framing.query.ts';
  import { portraitPair, readPortraitTheme } from '#lib/queries/portrait.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiArrowUpDown, mdiCompareHorizontal, mdiGrid, mdiSort } from '@mdi/js';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import PortraitTile from './PortraitTile.svelte';

  let { explore }: { explore: { theme: string; seed: number; anchor?: string } } = $props();
  const chunkSize = 80;
  let visible = $state(chunkSize);
  let missingVisible = $state(chunkSize);
  let progress = $state<{ done: number; total: number }>();
  let rule = $state<PortraitRule | 'default'>('default');
  let anchor = $state<PortraitAnchor>('auto');
  let farthest = $state(false);
  let grid = $state(false);
  let photos = $state.raw<Awaited<ReturnType<typeof readPortraitTheme>>>();
  let failed = $state(false);
  let request: AbortController | undefined;
  let selected = $state('');
  let choices = $state<string[]>([]);
  let picking = $state(false);
  let pair = $state.raw<AssetResponseDto[]>();
  let comparing = $state(false);
  let compareFailed = $state(false);
  let compare: AbortController | undefined;
  let toolbar: HTMLDivElement;
  const ruleLabel = $derived(rule === 'default' ? $t('portrait_sort.default') : $t(`portrait_sort.rules.${rule}`));
  const ranked = $derived(rule !== 'default' && photos ? rankPortraits(photos.entries, rule, anchor, farthest) : []);
  const measured = $derived(ranked.filter(({ measure }) => measure));
  const skipped = $derived(ranked.slice(measured.length));
  const missing = $derived(skipped.length + (photos?.unavailable.length ?? 0));
  const effective = $derived(rule === 'eyeLine' ? 'eyes' : anchor);
  const offsetText = (distance: number) =>
    $t('portrait_sort.deviation', { values: { percent: Number((distance * 100).toFixed(1)) + '%' } });

  onDestroy(() => {
    request?.abort();
    compare?.abort();
  });

  async function load() {
    request?.abort();
    const { signal } = (request = new AbortController());
    failed = false;
    progress = undefined;
    try {
      const data = await readPortraitTheme(explore.seed, signal, (done, total) => {
        progress = { done, total };
      });
      if (!signal.aborted) photos = data;
    } catch {
      if (!signal.aborted) {
        // 一路失败时中止另一批请求，避免后台继续读取或覆盖重试进度。
        request.abort();
        failed = true;
      }
    }
  }
  function resetPair() {
    compare?.abort();
    picking = false;
    pair = undefined;
    choices = [];
    comparing = compareFailed = false;
  }
  function resetScroll() {
    // 向前或向后浏览仍从新顺序的第一张开始。
    visible = missingVisible = chunkSize;
    toolbar.parentElement?.scrollTo({ top: 0 });
  }
  function sort(value: PortraitRule | 'default') {
    resetPair();
    rule = value;
    resetScroll();
    if (value === 'default') {
      request?.abort();
      photos = undefined;
      failed = false;
    } else if (!photos && (!request || request.signal.aborted || failed)) void load();
  }
  function update(updated: FramingEntry) {
    if (photos)
      photos = { ...photos, entries: photos.entries.map((item) => (item.id === updated.id ? updated : item)) };
  }
  function open(id: string) {
    if (!picking) {
      selected = id;
      return;
    }
    compareFailed = false;
    if (choices.includes(id)) choices = choices.filter((item) => item !== id);
    else if (choices.length < 2) choices = [...choices, id];
  }
  async function comparePhotos() {
    if (choices.length !== 2 || comparing) return;
    const { signal } = (compare = new AbortController());
    comparing = true;
    compareFailed = false;
    try {
      const assets = await portraitPair(choices, authManager.user.id, signal);
      if (!signal.aborted) pair = assets;
    } catch {
      if (!signal.aborted) compareFailed = true;
    } finally {
      if (!signal.aborted) comparing = false;
    }
  }
</script>

<div
  class="sticky -top-2 z-10 flex flex-wrap items-center gap-2 bg-immich-bg px-2 py-3 text-sm dark:bg-immich-dark-bg"
  bind:this={toolbar}
>
  <label class="sort-control font-medium text-primary">
    <Icon icon={mdiSort} size="18" />
    <select
      aria-label={$t('portrait_sort.title')}
      value={rule}
      onchange={(event) => sort(event.currentTarget.value as PortraitRule | 'default')}
    >
      <option value="default">{$t('portrait_sort.default')}</option>
      <optgroup label={$t('portrait_sort.title')}>
        {#each portraitRules as key (key)}
          <option value={key}>{$t(`portrait_sort.rules.${key}`)}</option>
        {/each}
      </optgroup>
    </select>
  </label>
  {#if rule !== 'default' && !page.params.assetId}
    <button
      class="sort-control"
      type="button"
      data-testid="portrait-direction"
      onclick={() => {
        farthest = !farthest;
        resetScroll();
      }}
    >
      <Icon icon={mdiArrowUpDown} size="18" />{$t(farthest ? 'portrait_sort.far' : 'portrait_sort.near')}
    </button>
    <label class="sort-control" class:opacity-70={rule === 'eyeLine'}>
      <span class="text-slate-600 dark:text-slate-300">{$t('portrait_sort.anchor')}</span>
      <select
        aria-label={$t('portrait_sort.anchor')}
        disabled={rule === 'eyeLine'}
        value={effective}
        onchange={(event) => {
          anchor = event.currentTarget.value as PortraitAnchor;
          resetPair();
          resetScroll();
        }}
      >
        {#each portraitAnchors as key (key)}
          <option value={key}>{$t(`portrait_sort.anchors.${key}`)}</option>
        {/each}
      </select>
    </label>
    <button type="button" class="sort-control" aria-pressed={grid} onclick={() => (grid = !grid)}>
      <Icon icon={mdiGrid} size="18" />{$t('portrait_sort.guides')}
    </button>
    {#if measured.length >= 2}
      <div class="flex gap-2 md:ms-auto">
        {#if picking}<button class="px-2" type="button" onclick={resetPair}>{$t('cancel')}</button>{/if}
        <button
          type="button"
          class="sort-control text-primary disabled:opacity-60"
          disabled={picking && (comparing || choices.length !== 2)}
          onclick={() => (picking ? void comparePhotos() : (picking = true))}
        >
          <Icon icon={mdiCompareHorizontal} size="18" />{picking
            ? $t('framing.start') + ' (' + choices.length + '/2)'
            : $t('framing.pair')}
        </button>
      </div>
    {/if}
  {/if}
</div>
{#if rule === 'default' || page.params.assetId}
  <SearchResults embedded collection={{ explore }} searchTerms={{}} />
{:else if failed}
  <p role="alert" class="p-4">
    {$t('loading_search_results_failed')}
    <button type="button" class="text-primary" onclick={load}>{$t('retry')}</button>
  </p>
{:else if !photos}
  <div class="flex flex-wrap items-center gap-3 p-4">
    <span role="status">{$t('portrait_sort.loading')}</span>
    {#if progress && progress.total > 0}
      <progress
        data-testid="portrait-progress"
        aria-label={$t('portrait_sort.loading')}
        value={progress.done}
        max={progress.total}
      ></progress>
      <span class="text-sm tabular-nums">{progress.done} / {progress.total}</span>
    {/if}
    <button type="button" class="px-2 py-1 text-primary" onclick={() => sort('default')}>{$t('cancel')}</button>
  </div>
{:else}
  <div class="px-2 pb-10">
    <p aria-live="polite" class="mb-3 text-sm text-slate-600 dark:text-slate-300">
      {$t('portrait_sort.count', { values: { count: measured.length, total: measured.length + missing } })}
      {#if measured.length > 0}
        · {picking ? $t('portrait_sort.pick') : $t(`portrait_sort.hint.${rule}`)}
      {:else if !missing}
        {$t('nothing_here_yet')}
      {/if}
    </p>
    {#if compareFailed}<p role="alert">{$t('loading_search_results_failed')}</p>{/if}
    <div class="portraits" data-testid="portrait-results">
      {#each measured.slice(0, visible) as { entry, measure } (entry.id)}
        {#if measure}
          <PortraitTile
            {entry}
            {measure}
            {grid}
            offset={offsetText(measure.distance)}
            choice={picking ? choices.indexOf(entry.id) : undefined}
            disabled={comparing || (choices.length === 2 && !choices.includes(entry.id))}
            onclick={() => open(entry.id)}
          />
        {/if}
      {/each}
    </div>
    {#if visible < measured.length}
      <button type="button" class="mx-auto block p-4 text-primary" onclick={() => (visible += chunkSize)}
        >{$t('load_more')}</button
      >
    {/if}
    {#if missing}
      <details class="mt-4 pb-8" open={measured.length === 0}>
        <summary class="cursor-pointer py-2 font-medium"
          >{$t('portrait_sort.missing', { values: { count: missing } })}</summary
        >
        <p class="mb-3 text-sm text-slate-600 dark:text-slate-300">{$t('portrait_sort.explain')}</p>
        <div class="grid grid-cols-3 gap-2 sm:grid-cols-5 lg:grid-cols-7">
          {#each skipped.slice(0, missingVisible) as { entry } (entry.id)}
            <button
              type="button"
              disabled={picking}
              onclick={() => open(entry.id)}
              class="overflow-hidden rounded-lg bg-black/10"
            >
              <img
                alt={$t('composition_review.title')}
                loading="lazy"
                class="aspect-square w-full object-contain"
                src={getAssetMediaUrl({ id: entry.id, size: AssetMediaSize.Thumbnail, cacheKey: entry.version })}
              />
            </button>
          {/each}
          {#each photos.unavailable.slice(0, Math.max(0, missingVisible - skipped.length)) as id (id)}
            <a href={Route.themeSearch('人像照片', id)} class="overflow-hidden rounded-lg bg-black/10">
              <img
                alt={$t('open')}
                loading="lazy"
                class="aspect-square w-full object-contain"
                src={getAssetMediaUrl({ id, size: AssetMediaSize.Thumbnail })}
              />
            </a>
          {/each}
        </div>
        {#if missingVisible < missing}
          <button type="button" class="mx-auto block p-4 text-primary" onclick={() => (missingVisible += chunkSize)}
            >{$t('load_more')}</button
          >
        {/if}
      </details>
    {/if}
  </div>
{/if}

{#if selected && rule !== 'default'}
  {#key selected}
    <FramingDialog
      id={selected}
      topic="portrait"
      ranking={{ rule, anchor: effective }}
      onchange={update}
      onclose={() => (selected = '')}
    />
  {/key}
{:else if pair && rule !== 'default'}
  <FramingPair
    assets={pair}
    preference={{
      a: { id: pair[0].id, version: photos?.entries?.find((p) => p.id === pair?.[0].id)?.version ?? '' },
      b: { id: pair[1].id, version: photos?.entries?.find((p) => p.id === pair?.[1].id)?.version ?? '' },
    }}
    onclose={resetPair}
    onreview={(id) => {
      resetPair();
      selected = id;
    }}
  >
    {#snippet differences()}
      <p class="text-sm font-semibold">{ruleLabel}</p>
      {#each choices as id, i (id)}
        {const point = $derived(measured.find((item) => item.entry.id === id)?.measure)}
        {#if point}<p class="text-sm">
            {'AB'[i]} · {$t(`composition_review.${point.point.kind}`)} · {offsetText(point.distance)}
          </p>{/if}
      {/each}
    {/snippet}
  </FramingPair>
{/if}

<style>
  .sort-control {
    display: inline-flex;
    max-width: 100%;
    align-items: center;
    gap: 0.4rem;
    min-height: 2.5rem;
    border-radius: 1.4rem;
    padding: 0 0.85rem;
    background: color-mix(in srgb, currentColor 6%, transparent);
  }
  .sort-control:hover,
  .sort-control[aria-pressed='true'] {
    color: light-dark(#3549ad, #b5c1ff);
    background: color-mix(in srgb, currentColor 13%, transparent);
  }
  select {
    cursor: pointer;
    min-height: 2.5rem;
    max-width: 100%;
  }
  option,
  optgroup {
    color: CanvasText;
    background: Canvas;
  }
  .portraits {
    display: flex;
    flex-wrap: wrap;
    gap: 0.55rem;
    --row: clamp(175px, 20vw, 320px);
  }
  .portraits::after {
    content: '';
    flex: 1000 1 0;
  }
  @media (max-width: 640px) {
    .sort-control {
      padding-inline: 0.65rem;
    }
    .portraits {
      --row: clamp(130px, 41vw, 220px);
    }
  }
</style>
