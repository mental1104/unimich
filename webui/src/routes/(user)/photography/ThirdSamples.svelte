<script lang="ts">
  import AssetViewer from '#lib/components/asset-viewer/AssetViewer.svelte';
  import Portal from '#lib/elements/Portal.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchFilter, type ResearchSample } from '#lib/queries/photography.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getAssetInfo, type AssetResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import EvidencePhoto from './EvidencePhoto.svelte';
  import type { Cohort, Pick } from './thirds.ts';

  let {
    owner,
    filters,
    left,
    right,
    target,
    refresh,
  }: { owner: string; filters: ResearchFilter[]; left: Pick; right?: Pick; target: Cohort; refresh: () => void } =
    $props();
  let index = $state(0),
    second = $state(0),
    review = $state(false),
    hidden = $state(false);
  const seed = crypto.randomUUID();
  function options(p: Pick, extra: ResearchFilter[] = [], scene = '') {
    return {
      ...getResearchQuery(owner, {
        x: p.field,
        y: 'shot',
        // 样片不需要全组分布，先按索引缩小候选，再复核图库权限。
        filters: [
          ...filters,
          ...extra,
          scene ? { field: 'scene', bucket: scene } : { field: p.field, bucket: p.bucket },
        ],
        selection: [],
        offset: 0,
        limit: 24,
        sort: 'random',
        seed,
        evidence: true,
      }),
      retry: (n: number, e: Error) => n < 3 && e.message.endsWith('503'),
      retryDelay: 650,
    };
  }
  const first = createQuery(
    () => options(left),
    () => queryClient,
  );
  const samples = $derived([...(first.data?.photos ?? [])].sort((a, b) => Number(!!b.scene) - Number(!!a.scene)));
  const photo = $derived(samples[index]);
  const scene = $derived(review ? photo?.scene : undefined);
  const other = createQuery(
    () => ({
      ...options(
        right ?? left,
        scene
          ? []
          : target === 'favorites'
            ? [{ field: 'favorite', bucket: 'yes' }]
            : [{ field: 'rating', bucket: '5' }],
        scene,
      ),
      enabled: !!(right || scene) && first.isSuccess,
    }),
    () => queryClient,
  );
  const four = createQuery(
    () => ({
      ...options(right ?? left, [{ field: 'rating', bucket: '4' }]),
      enabled: !!right && target === 'high' && other.isSuccess,
    }),
    () => queryClient,
  );
  const pool = $derived.by(() => {
    const list = other.data?.photos ?? [];
    if (scene)
      return list.filter(
        (p) => p.scene === scene && p.id !== photo.id && p.x !== photo.x && p.evidence?.outlines?.length,
      );
    return [...list, ...(four.data?.photos ?? [])].filter((p) => p.id !== photo?.id);
  });
  const paired = $derived(!!right || review);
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
  // 只核对当前场景的前几张候选，找不到共同人物时保留场景标签。
  const people = createQuery(
    () => ({
      queryKey: ['third-people', owner, photo?.id, scene, pool.slice(0, 6).map((p) => p.id)],
      enabled: !!scene && pool.length > 0,
      retry: false,
      gcTime: 0,
      refetchOnWindowFocus: false,
      queryFn: async ({ signal }) => {
        const visible = async (id: string) => {
          const value = await getAssetInfo({ id }, { signal });
          return value.ownerId === owner && !value.isTrashed
            ? (value.people?.filter((p) => !p.isHidden).map((p) => p.id) ?? [])
            : [];
        };
        const ids = await visible(photo.id);
        if (ids.length === 0) return [];
        const matches = await Promise.all(
          pool.slice(0, 6).map(async (item) => {
            const found = await visible(item.id);
            return found.some((id) => ids.includes(id)) ? item.id : '';
          }),
        );
        return matches.filter(Boolean);
      },
    }),
    () => queryClient,
  );
  const shared = (p: ResearchSample) => people.data?.includes(p.id) ?? false;
  const alternatives = $derived(scene ? [...pool].sort((a, b) => Number(shared(b)) - Number(shared(a))) : pool);
  $effect(() => {
    const next = samples[index + 1];
    if (!next) return;
    const preview = new Image();
    preview.fetchPriority = 'low';
    preview.src = getAssetMediaUrl({ id: next.id, cacheKey: next.version, size: AssetMediaSize.Preview });
  });
  const candidate = $derived(scene && people.isFetching ? undefined : alternatives[second]);
  const otherInfo = createQuery(
    () => info(candidate),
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
    else if (assetId === candidate?.id) void otherInfo.refetch();
    refresh();
  }
  onDestroy(() => {
    request?.abort();
    if (asset) assetViewerManager.showAssetViewer(false);
  });
</script>

{#snippet pane(
  p: ResearchSample | undefined,
  field: string,
  i: number,
  n: number,
  change: (n: number) => void,
  pending: boolean,
  error: boolean,
  retry: () => void,
)}
  <div class="min-w-0">
    <div class="h-[clamp(300px,48vh,560px)]">
      {#if p}{#key p.id}<EvidencePhoto {owner} {field} photo={p} {hidden} />{/key}
      {:else}<div class="grid h-full place-items-center rounded-2xl bg-subtle p-4 text-sm">
          {#if error}<button type="button" onclick={retry}>{$t('retry')}</button>{:else}{pending
              ? $t('loading')
              : scene
                ? $t('photoStudy.noScene')
                : $t('nothing_here_yet')}{/if}
        </div>{/if}
    </div>
    {#if p}
      {const detail = $derived(p.id === photo?.id ? mainInfo.data : otherInfo.data)}
      <div class="mt-2 flex flex-wrap items-center gap-2 text-xs">
        <button type="button" class="mr-auto py-2 text-primary" onclick={() => void show(p.id)}
          >{$t('photoStudy.detail')} ↗</button
        >

        {#if p.y === 'full' || p.y === 'waist'}<span>{$t(p.y === 'full' ? 'gear.shot_full' : 'gear.shot_waist')}</span
          >{/if}
        {#if detail?.exifInfo?.focalLength}<span data-testid="sample-focal">{detail.exifInfo.focalLength} mm</span>{/if}
        {#if detail?.exifInfo?.rating}<span>★ {detail.exifInfo.rating}</span>{/if}
        {#if detail}<span
            >{detail.isFavorite ? '♥ ' + $t('photography_research.liked') : $t('photography_research.unliked')}</span
          >{/if}
        {#if n > 1}
          <button
            type="button"
            class="size-8 rounded-full bg-subtle text-lg"
            aria-label={$t('previous')}
            onclick={() => change((i + n - 1) % n)}>‹</button
          >
          <span>{i + 1} / {n}</span>
          <button
            type="button"
            class="size-8 rounded-full bg-subtle text-lg"
            aria-label={$t('next')}
            onclick={() => change((i + 1) % n)}>›</button
          >
        {/if}
      </div>
    {/if}
  </div>
{/snippet}
<div class="min-w-0" class:expanded={review} data-reviewing={String(review)} data-testid="samples">
  <div class="grid gap-4" class:pair={paired}>
    {@render pane(
      photo,
      left.field,
      index,
      samples.length,
      (v) => {
        index = v;
        second = 0;
        hidden = false;
        review = false;
      },
      first.isPending,
      first.isError,
      () => void first.refetch(),
    )}
    {#if paired}
      {@render pane(
        candidate,
        right?.field ?? left.field,
        second,
        alternatives.length,
        (v) => (second = v),
        people.isFetching || other.isPending || (!!right && target === 'high' && four.isPending),
        other.isError || four.isError,
        () => {
          void other.refetch();
          if (right && target === 'high') void four.refetch();
        },
      )}
    {/if}
  </div>
  <div class="mt-2 flex flex-wrap items-center gap-3 text-xs">
    {#if !right && photo}
      <button
        type="button"
        class="rounded-full bg-subtle px-4 py-2 text-primary disabled:opacity-50"
        data-testid="scene-review"
        disabled={!photo.scene}
        aria-pressed={review}
        onclick={() => {
          hidden = false;
          review = !review;
          second = 0;
        }}>{review ? $t('photoStudy.habit') : $t('photoStudy.replay')}</button
      >
      {#if !photo.scene}<span>{$t('photoStudy.noScene')}</span>{:else if review && candidate}<span
          >{shared(candidate) ? $t('photoStudy.shared') : $t('photoStudy.sceneOnly')}</span
        >{/if}
    {:else if right}<span>{$t('photoStudy.independent')}</span>{/if}
    {#if paired}<button
        type="button"
        class="ml-auto p-2 text-primary"
        aria-pressed={hidden}
        onclick={() => (hidden = !hidden)}>{$t(hidden ? 'photoStudy.show' : 'photoStudy.hide')}</button
      >{/if}
    {#if failed}<span>{$t('error_title')}</span>{/if}
  </div>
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

<style>
  .expanded {
    grid-column: 1/-1;
  }
  @media (min-width: 700px) {
    .pair {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
