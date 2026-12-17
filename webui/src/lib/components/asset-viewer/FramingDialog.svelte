<script lang="ts">
  import CompositionReview from '#lib/components/asset-viewer/CompositionReview.svelte';
  import {
    portraitMeasure,
    type PortraitAnchor,
    type PortraitRule,
  } from '#lib/components/asset-viewer/portrait-ranking.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import {
    framingKey,
    framingTopics,
    reviewDetails,
    saveCorrection,
    type Correction,
    type FramingEntry,
    type Label,
    type Topic,
  } from '#lib/queries/framing.query.ts';
  import { Route } from '#lib/route.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { AssetTypeEnum, AssetVisibility, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiCheck, mdiClose, mdiHelp, mdiRestore, mdiStarOutline } from '@mdi/js';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteURL } from 'svelte/reactivity';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  let {
    id,
    topic,
    ranking,
    onclose,
    ondetails,
    onchange,
  }: {
    id: string;
    topic?: Topic;
    ranking?: { rule: PortraitRule; anchor: PortraitAnchor };
    onclose: () => void;
    ondetails?: () => void;
    onchange?: (entry: FramingEntry) => void;
  } = $props();
  let asset = $state.raw<AssetResponseDto>();
  let entry = $state.raw<FramingEntry>();
  let loading = $state(true);
  let retry = $state(0);
  let busy = $state(false);
  let message = $state('');
  const canOpenDetails = $derived(
    !!ondetails || (page.url.pathname.startsWith(Route.search()) && page.url.searchParams.has('theme')),
  );
  function openDetails() {
    if (!asset?.hasMetadata) return;
    if (!assetViewerManager.isShowDetailPanel) assetViewerManager.toggleDetailPanel();
    if (ondetails) {
      ondetails();
      return;
    }
    // 在同一搜索主题打开标准查看器，关闭大图后恢复原来的构图排序和位置。
    const url = new SvelteURL(Route.themeSearch(page.url.searchParams.get('theme') ?? 'all', id), page.url.href);
    url.search = page.url.search;
    url.searchParams.delete('review');
    onclose();
    handlePromiseError(goto(url, { reset: false }));
  }
  const chosen = $derived(topic ?? (entry && entry.snow > entry.portrait ? 'snow' : 'portrait'));
  const ranked = $derived(
    ranking && entry
      ? { rule: ranking.rule, measure: portraitMeasure(entry, ranking.rule, ranking.anchor) }
      : undefined,
  );
  const actions: [Label, string][] = [
    ['yes', mdiCheck],
    ['no', mdiClose],
    ['example', mdiStarOutline],
    ['unsure', mdiHelp],
  ];
  const controller = new AbortController();
  onDestroy(() => controller.abort());
  $effect(() => {
    void retry;
    const owner = authManager.user.id;
    const current = id;
    const fetcher = new AbortController();
    loading = true;
    asset = undefined;
    entry = undefined;
    void reviewDetails(current, fetcher.signal)
      .then((value) => {
        if (
          fetcher.signal.aborted ||
          value.asset.ownerId !== owner ||
          value.asset.type !== AssetTypeEnum.Image ||
          value.asset.visibility !== AssetVisibility.Timeline ||
          value.asset.isTrashed
        )
          return;
        asset = value.asset;
        entry = value.entry;
      })
      .catch(() => {})
      .finally(() => {
        if (!fetcher.signal.aborted) loading = false;
      });
    return () => fetcher.abort();
  });
  async function update(fields: Correction) {
    if (!entry || busy) return;
    busy = true;
    message = '';
    try {
      const updated = await saveCorrection(entry, fields, controller.signal);
      if (controller.signal.aborted || id !== updated.id) return;
      entry = updated;
      message = $t('framing.saved');
      onchange?.(updated);
      void queryClient.invalidateQueries({ queryKey: [framingKey, authManager.user.id] });
    } catch {
      message = $t('framing.write_failed');
    } finally {
      busy = false;
    }
  }
</script>

{#if asset && entry}
  <CompositionReview
    {asset}
    {ranked}
    analysis={entry.analysis ? { ...entry.analysis, topic: chosen } : undefined}
    manual={entry.manual}
    {message}
    {busy}
    {onclose}
    ondetails={canOpenDetails && asset.hasMetadata ? openDetails : undefined}
    onpoint={(manual) => void update({ topic: chosen, manual })}
  >
    {#snippet feedback()}
      <details open={!!topic} data-testid="composition-feedback">
        <summary>{$t('framing.feedback')}</summary>
        <div class="grid gap-2">
          {#each framingTopics as item (item)}
            {const label = $derived(entry?.[item === 'snow' ? 'snowLabel' : 'portraitLabel'])}
            <div class="flex flex-wrap items-center gap-1" role="group" aria-label={$t(`framing.${item}`)}>
              <span class="me-auto text-sm">{$t(`framing.${item}`)}</span>
              {#each actions as [action, icon] (action)}
                {const active = $derived(label === action)}
                <button
                  type="button"
                  aria-label={$t(`framing.${item}`) + ' · ' + $t(`framing.${action}`)}
                  title={$t(`framing.${action}`)}
                  aria-pressed={active}
                  class="flex size-9 items-center justify-center rounded-full hover:bg-white/20 {active
                    ? 'bg-white text-black'
                    : ''}"
                  disabled={busy}
                  onclick={() => void update({ topic: item, label: active ? 'reset' : action })}
                  ><Icon {icon} size="18" /></button
                >
              {/each}
            </div>
            {#if label}<button
                type="button"
                class="flex items-center gap-1 text-xs opacity-85"
                disabled={busy}
                onclick={() => void update({ topic: item, label: 'reset' })}
                ><Icon icon={mdiRestore} size="14" />{$t(`framing.${item}`)} · {$t(`framing.${label}`)} · {$t(
                  'framing.undo',
                )}</button
              >{/if}
          {/each}
          <span class="text-xs opacity-75">{$t('framing.help')}</span>
        </div>
      </details>
    {/snippet}
  </CompositionReview>
{:else}
  <div
    class="fixed inset-0 z-1100 flex flex-wrap items-center justify-center gap-4 bg-black/90 text-white"
    role="status"
  >
    {#if loading}{$t('loading')}{:else}{$t('loading_search_results_failed')}<button
        type="button"
        onclick={() => retry++}>{$t('retry')}</button
      >{/if}
    <button type="button" class="p-2" onclick={onclose}>{$t('close')}</button>
  </div>
{/if}
