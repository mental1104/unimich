<script lang="ts">
  import { focusTrap } from '#lib/actions/focus-trap.ts';
  import AssetViewer from '#lib/components/asset-viewer/AssetViewer.svelte';
  import { photoReviewKey } from '#lib/components/asset-viewer/photo-review.svelte.ts';
  import Portal from '#lib/elements/Portal.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchQuery, type ResearchSample } from '#lib/queries/photography.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getAssetInfo, type AssetResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { on } from 'svelte/events';
  import { snapshot } from '$app/navigation';
  import EvidencePhoto from './EvidencePhoto.svelte';
  import { openLayer, portraitLayer } from './portrait-history.ts';

  let {
    owner,
    field,
    bucket,
    query,
    refresh,
  }: { owner: string; field: string; bucket?: string; query: ResearchQuery; refresh: () => void } = $props();
  const result = createQuery(
    () => ({
      ...getResearchQuery(owner, query),
      staleTime: field.startsWith('portrait') ? 30_000 : 0,
      gcTime: field.startsWith('portrait') ? 30_000 : 0,
      retry: (n: number, e: Error) => n < 3 && e.message.endsWith('503'),
      retryDelay: 550,
    }),
    () => queryClient,
  );
  const studio = $derived(field.startsWith('portrait'));
  let ratio = $state(1);
  let selected = $state(''),
    hidden = $state(false);
  const expanded = $derived(studio && !!portraitLayer()?.expanded);
  if (studio)
    snapshot({
      id: 'portrait-sample-' + owner + JSON.stringify(query),
      capture: () => ({ selected, hidden }),
      restore: (value) => {
        if (!selected) ({ selected, hidden } = value);
      },
    });
  const photos = $derived(result.data?.photos ?? []);
  const photo = $derived(photos.find((item) => item.id === selected) ?? photos[0]);
  function step(n: number) {
    if (photo) selected = photos[(photos.indexOf(photo) + n + photos.length) % photos.length].id;
  }
  function info(item: ResearchSample | undefined) {
    const id = item?.id ?? '';
    return {
      queryKey: ['portrait-sample', owner, id, item?.version],
      enabled: !!id,
      retry: false,
      gcTime: 0,
      refetchOnWindowFocus: false,
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const value = await getAssetInfo({ id }, { signal });
        return value.ownerId === owner && !value.isTrashed ? value : null;
      },
    };
  }
  const mainInfo = createQuery(
    () => info(photo),
    () => queryClient,
  );
  let asset = $state.raw<AssetResponseDto>();
  let request: AbortController | undefined;
  let failed = $state(false);
  function show(id: string) {
    if (studio) return openLayer({ detail: id });
    return loadDetail(id);
  }
  async function loadDetail(id: string) {
    request?.abort();
    const controller = (request = new AbortController());
    failed = false;
    try {
      const value =
        studio && mainInfo.data?.id === id ? mainInfo.data : await getAssetInfo({ id }, { signal: controller.signal });
      if (!controller.signal.aborted && value.ownerId === owner && !value.isTrashed) asset = value;
    } catch {
      if (!controller.signal.aborted) failed = true;
    }
  }
  function close() {
    if (studio && portraitLayer()?.detail) history.back();
    else clearDetail();
  }
  $effect(() => {
    if (!studio) return;
    const id = portraitLayer()?.detail;
    untrack(() => {
      if (id) void loadDetail(id);
      else {
        request?.abort();
        if (asset) clearDetail();
      }
    });
  });
  function clearDetail() {
    const assetId = asset?.id;
    asset = undefined;
    assetViewerManager.showAssetViewer(false);
    if (assetId === photo?.id) void mainInfo.refetch();
    refresh();
  }
  // 详情的 Escape 会在冒泡阶段关闭查看器，提前判断避免一次退出两层。
  $effect(() => {
    if (!expanded) return;
    return on(
      globalThis,
      'keydown',
      (e) => {
        if (!(e instanceof KeyboardEvent) || asset) return;
        switch (e.key) {
          case 'Escape': {
            history.back();
            break;
          }
          case 'ArrowLeft': {
            step(-1);
            break;
          }
          case 'ArrowRight': {
            step(1);
            break;
          }
        }
      },
      { capture: true },
    );
  });
  onDestroy(() => {
    request?.abort();
    if (asset) assetViewerManager.showAssetViewer(false);
  });
</script>

{#snippet preview()}
  {#if photo}{#key photo.id}<EvidencePhoto
        {owner}
        {field}
        {photo}
        {bucket}
        {hidden}
        open={studio ? show : undefined}
        onRatio={studio ? (value) => (ratio = value) : undefined}
      />{/key}
  {:else}<div class="grid h-full place-items-center rounded-2xl bg-subtle text-sm">
      {#if result.isError}<button type="button" onclick={() => result.refetch()}>{$t('retry')}</button
        >{:else}{result.isPending ? $t('loading') : $t('nothing_here_yet')}{/if}
    </div>{/if}
  {#if studio && photo}
    <button
      type="button"
      class="tool top-3 right-3"
      aria-label={$t(expanded ? 'close' : 'photoStudy.expand')}
      aria-pressed={expanded}
      onclick={() => (expanded ? history.back() : openLayer({ expanded: true }))}>{expanded ? '×' : '⛶'}</button
    >
    {#if photos.length > 1}
      <button type="button" class="tool top-1/2 left-2" aria-label={$t('previous')} onclick={() => step(-1)}>‹</button>
      <button type="button" class="tool top-1/2 right-2" aria-label={$t('next')} onclick={() => step(1)}>›</button>
    {/if}{/if}
{/snippet}

<div class="min-w-0" data-testid="samples">
  <div
    style:aspect-ratio={studio ? Math.min(1.25, ratio) : undefined}
    class={studio ? 'relative max-h-[clamp(330px,53dvh,760px)] min-h-[320px] w-full' : 'h-[clamp(300px,45vh,540px)]'}
  >
    {#if expanded}
      <!-- 保留原位尺寸，跳出主内容的层叠上下文。详情查看器打开时让出顶层。 -->
      <Portal target="body">
        <div
          data-testid="portrait-fullscreen"
          role="dialog"
          aria-modal="true"
          aria-label={$t('photoStudy.expand')}
          use:focusTrap
          class="fixed inset-0 z-50 overflow-hidden bg-black p-2 text-white"
          class:invisible={!!asset}
          inert={!!asset}
        >
          {@render preview()}
        </div>
      </Portal>
    {:else if studio}
      <div class="absolute inset-0 overflow-hidden" data-testid="portrait-frame">{@render preview()}</div>
    {:else}
      {@render preview()}
    {/if}
  </div>
  {#if photo}
    {const p = $derived(photo)}
    {const detail = $derived(mainInfo.data)}
    <div class="mt-2 flex flex-wrap items-center gap-2 text-xs">
      {#if studio}<span class="tabular-nums">{photos.indexOf(p) + 1} / {photos.length}</span><button
          type="button"
          aria-pressed={!hidden}
          class="rounded-md p-2 aria-pressed:bg-white/10"
          onclick={() => (hidden = !hidden)}>{$t('photoStudy.guides')}</button
        >{:else}<span>{$t('photoStudy.example')}</span>{/if}<button
        type="button"
        class={studio ? 'mr-auto py-2 text-indigo-200' : 'mr-auto py-2 text-primary'}
        onclick={() => void show(p.id)}>{$t('photoStudy.detail')}</button
      >

      {#if p.y === 'full' || p.y === 'waist'}<span>{$t(p.y === 'full' ? 'gear.shot_full' : 'gear.shot_waist')}</span
        >{/if}
      {#if detail?.exifInfo?.focalLength}<span data-testid="sample-focal">{detail.exifInfo.focalLength} mm</span>{/if}
      {#if detail?.exifInfo?.rating}<span>★ {detail.exifInfo.rating}</span>{/if}
      {#if detail}<span
          >{detail.isFavorite ? '♥ ' + $t('photography_research.liked') : $t('photography_research.unliked')}</span
        >{/if}

      {#if failed}<span role="alert">{$t('error_title')}</span>{/if}
    </div>
    {#if studio}
      <div data-testid="portrait-film" class="mt-2 flex gap-2 overflow-x-auto p-1">
        {#each photos as item, i (item.id)}
          <button
            type="button"
            class="size-16 shrink-0 overflow-hidden rounded-md opacity-65 hover:opacity-100 aria-pressed:opacity-100 aria-pressed:outline-2 aria-pressed:outline-offset-2 aria-pressed:outline-indigo-300 md:size-20"
            aria-label={$t('photoStudy.example') + ' ' + (i + 1)}
            aria-pressed={item.id === p.id}
            onclick={() => (selected = item.id)}
            ondblclick={() => void show(item.id)}
          >
            <img
              class="size-full object-cover"
              alt=""
              src={getAssetMediaUrl({ id: item.id, cacheKey: item.version, size: AssetMediaSize.Thumbnail })}
            />
          </button>
        {/each}
      </div>
    {/if}{/if}
</div>

{#if asset}<Portal target="body"
    ><AssetViewer
      cursor={{ current: asset }}
      initialPortrait={studio
        ? {
            bucket,
            key: photoReviewKey(asset),
            guide: photos.find((item) => item.id === asset?.id)?.evidence?.portraitGuide,
          }
        : undefined}
      canPrevious={false}
      canNext={false}
      onNavigate={() => Promise.resolve(false)}
      onAssetChange={(v) => (asset = v)}
      onClose={close}
    /></Portal
  >{/if}

<style>
  .tool {
    position: absolute;
    background: #0009;
    color: white;
    border-radius: 50%;
    width: 36px;
    height: 36px;
    font-size: 23px;
    line-height: 1;
  }
  .tool:hover {
    background: #000;
  }
</style>
