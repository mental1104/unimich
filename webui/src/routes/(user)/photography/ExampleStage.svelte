<script lang="ts">
  import AssetViewer from '#lib/components/asset-viewer/AssetViewer.svelte';
  import Portal from '#lib/elements/Portal.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchQuery, type ResearchSample } from '#lib/queries/photography.query.ts';
  import { getAssetInfo, type AssetResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import EvidencePhoto from './EvidencePhoto.svelte';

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
      retry: (n: number, e: Error) => n < 3 && e.message.endsWith('503'),
      retryDelay: 550,
    }),
    () => queryClient,
  );
  const photo = $derived(result.data?.photos[0]);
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
  async function show(id: string) {
    request?.abort();
    const controller = (request = new AbortController());
    failed = false;
    try {
      const value = await getAssetInfo({ id }, { signal: controller.signal });
      if (!controller.signal.aborted && value.ownerId === owner && !value.isTrashed) asset = value;
    } catch {
      if (!controller.signal.aborted) failed = true;
    }
  }
  function close() {
    const assetId = asset?.id;
    asset = undefined;
    assetViewerManager.showAssetViewer(false);
    if (assetId === photo?.id) void mainInfo.refetch();
    refresh();
  }
  onDestroy(() => {
    request?.abort();
    if (asset) assetViewerManager.showAssetViewer(false);
  });
</script>

<div class="min-w-0" data-testid="samples">
  <div class="h-[clamp(300px,45vh,540px)]">
    {#if photo}{#key photo.id}<EvidencePhoto {owner} {field} {photo} {bucket} />{/key}
    {:else}<div class="grid h-full place-items-center rounded-2xl bg-subtle text-sm">
        {#if result.isError}<button type="button" onclick={() => result.refetch()}>{$t('retry')}</button
          >{:else}{result.isPending ? $t('loading') : $t('nothing_here_yet')}{/if}
      </div>{/if}
  </div>
  {#if photo}
    {const p = $derived(photo)}
    {const detail = $derived(mainInfo.data)}
    <div class="mt-2 flex flex-wrap items-center gap-2 text-xs">
      <span>{$t('photoStudy.example')}</span><button
        type="button"
        class="mr-auto py-2 text-primary"
        onclick={() => void show(p.id)}>{$t('photoStudy.detail')} ↗</button
      >

      {#if p.y === 'full' || p.y === 'waist'}<span>{$t(p.y === 'full' ? 'gear.shot_full' : 'gear.shot_waist')}</span
        >{/if}
      {#if detail?.exifInfo?.focalLength}<span data-testid="sample-focal">{detail.exifInfo.focalLength} mm</span>{/if}
      {#if detail?.exifInfo?.rating}<span>★ {detail.exifInfo.rating}</span>{/if}
      {#if detail}<span
          >{detail.isFavorite ? '♥ ' + $t('photography_research.liked') : $t('photography_research.unliked')}</span
        >{/if}

      {#if failed}<span role="alert">{$t('error_title')}</span>{/if}
    </div>{/if}
</div>
{#if asset}<Portal target="body"
    ><AssetViewer
      cursor={{ current: asset }}
      canPrevious={false}
      canNext={false}
      onNavigate={() => Promise.resolve(false)}
      onAssetChange={(v) => (asset = v)}
      onClose={close}
    /></Portal
  >{/if}
