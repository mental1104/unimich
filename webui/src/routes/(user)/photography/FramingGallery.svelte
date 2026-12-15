<script lang="ts">
  import FramingDialog from '#lib/components/asset-viewer/FramingDialog.svelte';
  import FramingPair from '#lib/components/asset-viewer/FramingPair.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import {
    framingModes,
    mergeFramingPage,
    readFramingPage,
    type FramingEntry,
    type FramingMode,
    type Topic,
  } from '#lib/queries/framing.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, AssetTypeEnum, AssetVisibility, getAssetInfo, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiCheck, mdiCompareHorizontal, mdiImageFilterCenterFocus, mdiStar } from '@mdi/js';
  import { onDestroy, onMount } from 'svelte';
  import { t } from 'svelte-i18n';

  let { topic }: { topic: Topic } = $props();
  let mode = $state<FramingMode>('featured');
  let entries = $state.raw<FramingEntry[]>([]);
  let offset = $state<number | null>(0);
  let loading = $state(false);
  let failed = $state(false);
  let selected = $state('');
  let picking = $state(false);
  let choices = $state.raw<string[]>([]);
  let pair = $state.raw<[AssetResponseDto, AssetResponseDto]>();
  let selecting = $state(false);
  let compareFailed = $state(false);
  let request: AbortController | undefined;
  let compare: AbortController | undefined;
  let changed = false;
  onDestroy(() => {
    request?.abort();
    compare?.abort();
  });
  async function load(next: number) {
    request?.abort();
    const { signal } = (request = new AbortController());
    loading = true;
    failed = false;
    try {
      const page = await readFramingPage(topic, mode, next, signal);
      if (signal.aborted) return;
      entries = mergeFramingPage(next === 0 ? [] : entries, page);
      offset = page.nextOffset;
    } catch {
      if (!signal.aborted) failed = true;
    } finally {
      if (!signal.aborted) loading = false;
    }
  }
  function resetPick() {
    compare?.abort();
    picking = false;
    choices = [];
    pair = undefined;
    selecting = false;
    compareFailed = false;
  }
  function start(value: FramingMode) {
    resetPick();
    mode = value;
    entries = [];
    offset = 0;
    void load(0);
  }
  onMount(() => start('featured'));
  function open(id: string) {
    if (!picking) {
      selected = id;
      return;
    }
    compareFailed = false;
    if (choices.includes(id)) {
      choices = choices.filter((item) => item !== id);
      return;
    }
    if (choices.length < 2) choices = [...choices, id];
  }
  async function comparePair() {
    if (choices.length !== 2 || selecting) return;
    const { signal } = (compare = new AbortController());
    selecting = true;
    compareFailed = false;
    try {
      const [a, b] = await Promise.all(choices.map((id) => getAssetInfo({ id }, { signal })));
      if (signal.aborted) return;
      if (
        [a, b].some(
          (item, i) =>
            item.id !== choices[i] ||
            item.ownerId !== authManager.user.id ||
            item.type !== AssetTypeEnum.Image ||
            item.visibility !== AssetVisibility.Timeline ||
            item.isTrashed,
        )
      )
        throw new Error('Photo unavailable');
      pair = [a, b];
    } catch {
      if (!signal.aborted) compareFailed = true;
    } finally {
      if (!signal.aborted) selecting = false;
    }
  }
  function refresh(value: FramingEntry) {
    const key = topic === 'snow' ? 'snowLabel' : 'portraitLabel';
    changed ||= entries.find((item) => item.id === selected)?.[key] !== value[key];
    entries = entries.map((item) => (item.id === value.id ? value : item));
  }
  function closeReview() {
    selected = '';
    if (changed) {
      changed = false;
      start(mode);
    }
  }
</script>

<div class="mx-auto max-w-[1500px] px-2 pb-10 md:px-5">
  <div
    class="sticky top-0 z-10 flex flex-wrap items-center justify-between gap-2 bg-immich-bg py-3 dark:bg-immich-dark-bg"
  >
    <div class="flex flex-wrap gap-1">
      {#each framingModes as m (m)}
        <button
          type="button"
          class="rounded-full px-4 py-2 text-sm hover:bg-subtle {mode === m ? 'bg-immich-primary/15 text-primary' : ''}"
          aria-pressed={mode === m}
          onclick={() => start(m)}>{$t(`framing.${m}`)}</button
        >
      {/each}
    </div>
    <div class="flex gap-2">
      {#if picking}<button type="button" class="px-3 text-sm" onclick={resetPick}>{$t('cancel')}</button>{/if}
      <button
        type="button"
        class="flex items-center gap-2 rounded-full bg-immich-primary px-4 py-2 text-sm font-medium text-white disabled:opacity-60"
        disabled={picking && (choices.length !== 2 || selecting)}
        onclick={() => (picking ? void comparePair() : (picking = true))}
      >
        <Icon icon={mdiCompareHorizontal} size="19" />{picking
          ? $t('framing.start') + ' (' + choices.length + '/2)'
          : $t('framing.pair')}
      </button>
    </div>
  </div>
  <p class="mb-4 text-sm text-subtle">
    {$t(picking ? 'framing.pick' : mode === 'review' ? 'framing.review_help' : 'framing.open')}
  </p>
  {#if compareFailed}<p role="alert">{$t('loading_search_results_failed')}</p>{/if}
  <div class="grid grid-cols-2 gap-2 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
    {#each entries as entry, index (entry.id)}
      {const label = $derived(topic === 'snow' ? entry.snowLabel : entry.portraitLabel)}
      {const choice = $derived(choices.indexOf(entry.id))}
      <button
        type="button"
        class="group relative isolate aspect-4/3 overflow-hidden rounded-xl bg-neutral-800 text-white"
        aria-label={$t('composition_review.title') + ' ' + (index + 1)}
        aria-pressed={picking ? choice !== -1 : undefined}
        disabled={selecting || (picking && choice === -1 && choices.length === 2)}
        onclick={() => open(entry.id)}
      >
        <img
          alt=""
          loading="lazy"
          class="size-full object-cover group-hover:scale-105 motion-safe:transition-transform motion-safe:duration-300"
          src={getAssetMediaUrl({ id: entry.id, cacheKey: entry.version, size: AssetMediaSize.Thumbnail })}
        />
        {#if picking}
          <span
            class="absolute inset-e-2 top-2 flex size-8 items-center justify-center rounded-full border-2 border-white {choice ===
            -1
              ? 'bg-black/35'
              : 'bg-immich-primary'}">{choice === -1 ? '' : 'AB'[choice]}</span
          >
        {:else if label === 'yes' || label === 'example'}
          <span class="absolute inset-e-2 top-2 rounded-full bg-black/50 p-1.5"
            ><Icon icon={label === 'example' ? mdiStar : mdiCheck} size="16" /></span
          >
        {:else if entry.analysis?.points.some((p) => p.kind === (topic === 'snow' ? 'peak' : 'eye'))}
          <span
            class="absolute inset-e-2 bottom-2 rounded-lg bg-black/50 p-1.5"
            title={$t(topic === 'snow' ? 'composition_review.peak' : 'composition_review.eye')}
            ><Icon icon={mdiImageFilterCenterFocus} size="16" /></span
          >
        {/if}
      </button>
    {/each}
  </div>
  <div class="flex justify-center gap-3 py-6">
    {#if failed}<span role="alert">{$t('loading_search_results_failed')}</span>{/if}
    {#if loading}{$t('loading')}
    {:else if offset !== null}
      <button type="button" class="text-primary" onclick={() => void load(offset ?? 0)}
        >{$t(failed ? 'retry' : 'framing.more')}</button
      >
    {:else if entries.length === 0}{$t('nothing_here_yet')}{/if}
  </div>
</div>
{#if selected}
  {#key selected}<FramingDialog id={selected} {topic} onclose={closeReview} onchange={refresh} />{/key}
{:else if pair}
  <FramingPair
    assets={pair}
    preference={{
      a: { id: pair[0].id, version: entries?.find((p) => p.id === pair?.[0].id)?.version ?? '' },
      b: { id: pair[1].id, version: entries?.find((p) => p.id === pair?.[1].id)?.version ?? '' },
    }}
    onclose={resetPick}
    onreview={(id) => {
      resetPick();
      selected = id;
    }}
  />
{/if}
