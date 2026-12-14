<script lang="ts">
  import { reviewTopics } from '#lib/components/asset-viewer/photography.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getExploreThemesQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { exploreCoverIds } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import { Icon } from '@immich/ui';
  import { mdiApps, mdiArrowLeft } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { throttle } from 'lodash-es';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import type { PageData } from './$types';
  import ExploreThemeCover from './ExploreThemeCover.svelte';
  import FramingCovers from './FramingCovers.svelte';
  import FramingGallery from './FramingGallery.svelte';
  import ReviewGallery from './ReviewGallery.svelte';
  import ReviewNav from './ReviewNav.svelte';

  let { data }: { data: PageData } = $props();
  const query = createQuery(getExploreThemesQuery, () => queryClient);

  const selected = $derived(page.url.searchParams.get('theme'));
  const cover = createQuery(
    () => ({
      queryKey: ['explore-latest-ids', authManager.user.id],
      enabled: !selected,
      queryFn: ({ signal }) => exploreCoverIds(undefined, signal),
      refetchOnMount: 'always' as const,
      refetchOnWindowFocus: 'always' as const,
      refetchInterval: 30_000,
    }),
    () => queryClient,
  );
  // 批量入库合并通知，打开主题后保持当前批次，不在查看大图时插入照片。
  $effect(() => {
    if (selected) return;
    const refresh = throttle(() => {
      void cover.refetch();
    }, 1500);
    const off = [
      websocketEvents.on('on_upload_success', refresh),
      websocketEvents.on('on_asset_trash', refresh),
      websocketEvents.on('on_asset_delete', refresh),
      websocketEvents.on('on_asset_update', refresh),
    ];
    return () => {
      refresh.cancel();
      for (const unsubscribe of off) unsubscribe();
    };
  });
  const review = $derived(reviewTopics.find((name) => name === selected));
  const latest = $derived(selected === 'latest');
  const topic = $derived(selected === 'snow' || selected === 'portrait' ? selected : undefined);
  const theme = $derived(query.data?.find((item) => item.albumName === selected));
  // 三列布局中，横幅占两列，山川主题占两行。封面只用于探索，不写回相册。
  const layout = [
    { name: '城市夜色', shape: 'tile' },
    { name: '人像照片', shape: 'tile' },
    { name: '山川与雪山', shape: 'portrait' },
    { name: '江河湖海', shape: 'wide' },
    { name: '花草植物', shape: 'tile' },
    { name: '动物与飞鸟', shape: 'tile' },
    { name: '建筑与古迹', shape: 'wide' },
    { name: '美食与餐桌', shape: 'tile' },
  ];
  const snapshots = $derived(
    layout.flatMap(({ name, shape }) => {
      const album = query.data?.find((item) => item.albumName === name);
      return album ? { ...album, shape } : [];
    }),
  );
  const covers = createQuery(
    () => {
      const ids = snapshots.map((album) => album.id);
      return {
        queryKey: ['explore-cover-ids', authManager.user.id, ids],
        enabled: !selected && ids.length > 0,
        staleTime: Infinity,
        queryFn: ({ signal }) => exploreCoverIds(ids, signal),
      };
    },
    () => queryClient,
  );
  const themes = $derived.by(() => {
    const newest = cover.data?.latest?.[0];
    return newest
      ? [
          {
            id: 'latest',
            shape: 'hero',
            albumName: $t('explore_latest'),
            albumThumbnailAssetId: newest,
            assetCount: cover.data?.latest.length,
          },
          ...snapshots,
        ]
      : snapshots;
  });
</script>

<UserPageLayout
  title={review
    ? $t('photography.title')
    : topic
      ? $t(`framing.${topic}`)
      : latest
        ? $t('explore_latest')
        : (theme?.albumName ?? data.meta.title)}
>
  {#snippet buttons()}
    {#if selected}
      <a href={Route.explore()} class="flex items-center gap-2 rounded-full px-4 py-2 text-primary hover:bg-subtle">
        <Icon icon={mdiArrowLeft} size="20" />{$t('explore')}
      </a>
    {/if}
  {/snippet}
  {#if !selected || review}
    <ReviewNav active={review} />
  {/if}
  {#if review}
    {#key review + authManager.user.id}<ReviewGallery topic={review} />{/key}
  {:else if topic}
    {#key topic + authManager.user.id}<FramingGallery {topic} />{/key}
  {:else if latest}
    <SearchResults embedded collection={{ latest: true }} searchTerms={{}} />
  {:else if query.isPending || (!selected && cover.isPending)}
    <div class="m-4 grid grid-cols-2 gap-4 lg:grid-cols-3" aria-busy="true">
      {#each Array.from({ length: 9 }) as _, i (i)}<div
          class="aspect-5/4 animate-pulse rounded-2xl bg-subtle"
        ></div>{/each}
    </div>
  {:else if query.isError}
    <div role="alert" class="p-6">
      {$t('error_loading_albums')}
      <button type="button" class="ms-3 text-primary" onclick={() => query.refetch()}>{$t('retry')}</button>
    </div>
  {:else if theme}
    {#key theme.id}
      <SearchResults embedded collection={{ albumIds: [theme.id] }} searchTerms={{}} />
    {/key}
  {:else if !selected && cover.isError && themes.length === 0}
    <div role="alert" class="p-6">
      {$t('loading_search_results_failed')}
      <button type="button" class="ms-3 text-primary" onclick={() => cover.refetch()}>{$t('retry')}</button>
    </div>
  {:else if selected || themes.length === 0}
    {#if !selected}<div class="mx-4 grid auto-rows-[clamp(160px,20vw,350px)]"><FramingCovers /></div>{/if}
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {:else}
    <div class="explore-frame">
      <div class="mosaic">
        {#each themes as item, position (item.id)}
          {const ids = $derived(item.id === 'latest' ? cover.data?.latest : covers.data?.[item.id])}
          {const pool = $derived(
            ids?.length ? ids : covers.isError && item.albumThumbnailAssetId ? [item.albumThumbnailAssetId] : [],
          )}
          <div class="group relative isolate overflow-hidden rounded-2xl bg-neutral-800 text-white {item.shape}">
            {#if pool.length}
              <ExploreThemeCover albumId={item.id} name={item.albumName} ids={pool} {position} />
            {/if}
            <div class="caption pointer-events-none absolute inset-0 flex flex-col justify-end p-4 md:p-6">
              <h2 class="font-semibold tracking-wide">{item.albumName}</h2>
              <p class="mt-1 text-xs text-white/80 md:text-sm">
                {$t('collection_count', { values: { count: item.assetCount } })}
              </p>
            </div>
            <a
              href={Route.explore(item.id === 'latest' ? 'latest' : item.albumName)}
              aria-label={item.albumName + ' · ' + $t('view_all')}
              title={$t('view_all')}
              class="absolute rounded-2xl focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-white {pool.length >
              0
                ? 'inset-e-2 top-2 md:inset-e-4 md:top-4'
                : 'inset-0 p-2 md:p-4'}"
            >
              <span
                class="ms-auto flex size-11 items-center justify-center rounded-full bg-black/50 text-white hover:bg-black/75"
              >
                <Icon icon={mdiApps} size="22" />
              </span>
            </a>
          </div>
          {#if position === 0}<FramingCovers />{/if}
        {/each}
      </div>
    </div>
  {/if}
</UserPageLayout>

<style>
  .explore-frame {
    container-type: inline-size;
    max-width: 1500px;
    margin: auto;
    padding: clamp(2px, 1vw, 16px);
  }
  .mosaic {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-auto-rows: 36cqw;
    gap: clamp(8px, 1.2cqw, 18px);
  }
  .hero,
  .wide {
    grid-column: span 2;
  }
  .hero {
    grid-row: span 2;
  }
  .caption {
    background: linear-gradient(0deg, rgb(0 0 0 / 76%), transparent 65%);
    text-shadow: 0 1px 6px rgb(0 0 0 / 35%);
  }
  h2 {
    font-size: clamp(1rem, 1.8cqw, 1.75rem);
  }
  .hero h2 {
    font-size: clamp(1.8rem, 3.3cqw, 3.4rem);
  }
  @container (min-width: 760px) {
    .mosaic {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      grid-auto-rows: 20cqw;
    }
    .portrait {
      grid-row: span 2;
    }
    .hero .caption {
      padding: 3cqw;
    }
  }
  @container (width < 760px) {
    .portrait {
      grid-row: span 2;
    }
    .wide {
      grid-column: span 1;
    }
    .tile:last-child {
      grid-column: span 2;
    }
  }
</style>
