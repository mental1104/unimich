<script lang="ts">
  import FramingPair from '#lib/components/asset-viewer/FramingPair.svelte';
  import {
    bandValues,
    hasHeat,
    measure,
    reviewTiles,
    type ReviewTopic,
  } from '#lib/components/asset-viewer/photography.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import PhotoReviewModal from '#lib/modals/PhotoReviewModal.svelte';
  import { queryClient } from '#lib/queries/client.ts';
  import {
    getScenePairQuery,
    getSubjectsQuery,
    lightTypes,
    subjectRoles,
    type ScenePair,
    type SubjectEntry,
    type SubjectFilter,
  } from '#lib/queries/framing.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon, modalManager } from '@immich/ui';
  import { mdiCheckCircle, mdiCompareHorizontal } from '@mdi/js';
  import { createInfiniteQuery, createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';

  let { topic, preview = false }: { topic: ReviewTopic; preview?: boolean } = $props();
  const owner = $derived(authManager.user.id);
  const scenes = $derived(topic === 'scenes');
  const filters = $derived(['all', ...(topic === 'subjects' ? subjectRoles : lightTypes)] as const);
  let choice = $state(0);
  let filter = $state<SubjectFilter>('all');
  let closeViewer: (() => void) | undefined;
  onDestroy(() => closeViewer?.());
  let group = $state.raw<SubjectEntry[]>([]);
  let indexes = $state([0, 1]);
  const pair = $derived<ScenePair | undefined>(group.length >= 2 ? [group[indexes[0]], group[indexes[1]]] : undefined);
  const list = createInfiniteQuery(
    () => getSubjectsQuery(owner, scenes ? 'scenes' : filter),
    () => queryClient,
  );
  const tiles = $derived(reviewTiles(list.data?.pages.flatMap((page) => page.items) ?? [], scenes));
  const comparison = createQuery(
    () => getScenePairQuery(owner, pair),
    () => queryClient,
  );
  const rows = $derived.by(() => {
    if (!comparison.data) return [];
    const values = comparison.data.map(({ entry }) => {
      const review = entry.review;
      return [
        $t(`photography.${entry.choice?.role ?? review.role}`),
        $t(`photography.${review.light}`),
        hasHeat(review) ? measure(review.a50) + '%' : '—',
        review.vertical + '/64',
        bandValues(review),
      ];
    });
    return (['role', 'light', 'a50', 'vertical', 'brightness'] as const).map((name, i) => ({
      name,
      a: values[0][i],
      b: values[1][i],
    }));
  });

  async function show(entry: SubjectEntry) {
    if (closeViewer) return;
    // 盲选揭晓后的单张复盘只属于这一对，不能跳入未揭晓的其他组。
    const browse = scenes
      ? undefined
      : {
          get entries() {
            return tiles;
          },
          get more() {
            return list.hasNextPage;
          },
          async load() {
            const result = await list.fetchNextPage();
            return !result.isError;
          },
        };
    const viewer = modalManager.open(PhotoReviewModal, { entry, owner, lighting: topic === 'lighting', browse });
    closeViewer = () => void viewer.close(false);
    const refresh = await viewer.onClose;
    closeViewer = undefined;
    if (refresh) void list.refetch();
  }

  function open(tile: SubjectEntry[]) {
    if (scenes) {
      indexes = [0, 1];
      group = tile;
    } else void show(tile[0]);
  }

  // 依次轮换组内所有不重复的两张照片，保持盲选，不预显指标。
  function nextPair() {
    const [a, b] = indexes;
    indexes = b + 1 < group.length ? [a, b + 1] : a + 2 < group.length ? [a + 1, a + 2] : [0, 1];
  }
</script>

<div class={preview ? '' : 'mx-auto max-w-[1500px] px-2 pb-10 md:px-4'}>
  {#if !preview}
    <p class="my-4 text-sm text-slate-600 dark:text-slate-300">{$t(`photography.${topic}_intro`)}</p>
    {#if !scenes}
      <div class="mb-4 flex flex-wrap gap-1">
        {#each filters as value (value)}
          <button
            type="button"
            data-testid={'review-filter-' + value}
            class="rounded-full px-4 py-2 text-sm hover:bg-subtle aria-pressed:bg-immich-primary/15 aria-pressed:text-primary dark:aria-pressed:bg-immich-dark-primary/15"
            aria-pressed={filter === value}
            onclick={() => (filter = value)}>{$t(`photography.${value}`)}</button
          >
        {/each}
      </div>
    {/if}
  {/if}
  {#if group.length > 0 && !comparison.data}
    <div class="flex items-center gap-4 py-3 text-sm" role="status">
      {#if comparison.isError}
        {$t('loading_search_results_failed')}
        <button type="button" class="text-primary" onclick={() => void comparison.refetch()}>{$t('retry')}</button>
        <button
          type="button"
          class="text-primary"
          onclick={() => {
            group = [];
            void list.refetch();
          }}>{$t('photography.refresh')}</button
        >
      {:else}
        {$t('loading')}
      {/if}
      <button type="button" class="text-primary" onclick={() => (group = [])}>{$t('cancel')}</button>
    </div>
  {/if}
  {#if preview}
    {#if tiles[choice]}
      <button
        type="button"
        data-testid="scene-preview"
        class="group grid w-full grid-cols-2 gap-2 md:gap-4"
        aria-label={$t('framing.pair')}
        onclick={() => open(tiles[choice])}
      >
        {#each tiles[choice].slice(0, 2) as entry, i (entry.id)}
          <span
            class="relative block aspect-3/2 overflow-hidden rounded-lg bg-subtle group-hover:ring-2 group-hover:ring-primary"
          >
            <img
              alt=""
              loading="lazy"
              class="size-full object-contain"
              src={getAssetMediaUrl({ id: entry.id, cacheKey: entry.version, size: AssetMediaSize.Preview })}
            />
            <span class="absolute inset-s-2 bottom-2 rounded-full bg-black/60 px-3 py-1 text-sm text-white"
              >{'AB'[i]}</span
            >
          </span>
        {/each}
      </button>
      <div class="mt-4 flex items-center justify-center gap-6 text-sm">
        <button
          type="button"
          class="flex items-center gap-2 rounded-full bg-subtle px-5 py-3 font-semibold hover:text-primary"
          onclick={() => open(tiles[choice])}><Icon icon={mdiCompareHorizontal} size="19" />{$t('framing.pair')}</button
        >
        {#if tiles.length > 1}<button
            type="button"
            class="py-3 text-primary"
            onclick={() => (choice = (choice + 1) % tiles.length)}>{$t('photography_research.another')}</button
          >{/if}
      </div>
    {/if}
  {:else}
    <div class="grid grid-cols-2 gap-2 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
      {#each tiles as tile, index (scenes ? tile[0].scene : tile[0].id)}
        {const entry = $derived(tile[0])}
        {const value = $derived(topic === 'lighting' ? entry.review.light : (entry.choice?.role ?? entry.review.role))}
        <button
          type="button"
          data-testid="review-tile"
          class="group relative isolate aspect-4/3 overflow-hidden rounded-lg bg-subtle text-white"
          aria-label={$t(`photography.${topic}`) +
            ' ' +
            (index + 1) +
            ' · ' +
            (scenes ? $t('photography.group_count', { values: { count: tile.length } }) : $t(`photography.${value}`))}
          onclick={() => open(tile)}
        >
          <img
            alt=""
            loading="lazy"
            class="size-full object-contain"
            src={getAssetMediaUrl({ id: entry.id, cacheKey: entry.version, size: AssetMediaSize.Thumbnail })}
          />
          <span class="absolute inset-s-2 bottom-2 flex items-center gap-1 rounded-lg bg-black/65 px-2 py-1 text-xs">
            {#if scenes}
              <Icon icon={mdiCompareHorizontal} size="17" />{$t('photography.group_count', {
                values: { count: tile.length },
              })}
            {:else}
              {#if topic === 'subjects' && entry.choice}<Icon icon={mdiCheckCircle} size="15" />{/if}
              {$t(`photography.${value}`)}
            {/if}
          </span>
        </button>
      {/each}
    </div>
  {/if}
  <div class="flex flex-wrap justify-center gap-3 py-6 text-sm">
    {#if list.isFetching}
      <span role="status">{$t('loading')}</span>
    {:else if list.isError}
      <span role="alert">{$t('loading_search_results_failed')}</span>
      <button
        type="button"
        class="text-primary"
        onclick={() => (list.isFetchNextPageError ? list.fetchNextPage() : list.refetch())}>{$t('retry')}</button
      >
    {:else if list.hasNextPage && (!preview || tiles.length === 0)}
      <button type="button" class="text-primary" onclick={() => void list.fetchNextPage()}>{$t('framing.more')}</button>
    {:else if tiles.length === 0}
      <span class="text-slate-600 dark:text-slate-300"
        >{$t(scenes ? 'photography.empty_scenes' : 'photography.empty')}</span
      >
    {/if}
  </div>
</div>
{#if pair && comparison.data}
  <FramingPair
    assets={comparison.data.map((item) => item.asset)}
    preference={{ a: pair[0], b: pair[1] }}
    onclose={() => (group = [])}
    onnext={group.length > 2 ? nextPair : undefined}
    onreview={(id) => {
      const item = comparison.data?.find((item) => item.entry.id === id);
      if (item) void show(item.entry);
      group = [];
    }}
  >
    {#snippet differences()}
      <table data-testid="review-differences" class="mb-4 w-full table-fixed text-sm tabular-nums">
        <thead>
          <tr><th scope="col">A</th><th scope="col">{$t('photography.difference')}</th><th scope="col">B</th></tr>
        </thead>
        <tbody>
          {#each rows as row (row.name)}
            <tr class={row.a === row.b || row.a === '—' || row.b === '—' ? '' : 'bg-[#1c2530] text-[#8bd7ff]'}>
              <td dir="auto">{row.a}</td>
              <th class="py-1 text-xs font-normal text-[#aeb9ca]" scope="row">{$t(`photography.${row.name}`)}</th>
              <td dir="auto">{row.b}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/snippet}
  </FramingPair>
{/if}
