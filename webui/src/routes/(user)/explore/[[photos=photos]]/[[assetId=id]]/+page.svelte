<script lang="ts">
  import AlbumCover from '#lib/components/album-page/AlbumCover.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getExploreThemesQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { latestPhotos, themeCovers } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { throttle } from 'lodash-es';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import type { PageData } from './$types';
  import ExploreThemeCover from './ExploreThemeCover.svelte';

  let { data }: { data: PageData } = $props();
  const query = createQuery(getExploreThemesQuery, () => queryClient);

  const selected = $derived(page.url.searchParams.get('theme'));
  const cover = createQuery(
    () => ({
      queryKey: ['explore-latest', authManager.user.id],
      enabled: !selected,
      queryFn: ({ signal }) => latestPhotos('latestCovers', signal),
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
  const latest = $derived(selected === 'latest');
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
      const ratios = snapshots.map(({ shape }) => (shape === 'wide' ? 3.2 : shape === 'portrait' ? 0.76 : 1.55));
      return {
        queryKey: ['explore-covers', authManager.user.id, ids, ratios],
        enabled: !selected && ids.length > 0,
        staleTime: Infinity,
        queryFn: ({ signal }) => themeCovers(ids, ratios, signal),
      };
    },
    () => queryClient,
  );
  let slide = $state(0);
  let paused = $state(false);
  $effect(() => {
    const items = cover.data?.items;
    slide = 0;
    if (selected || !items || items.length < 2) return;
    const reduced = matchMedia('(prefers-reduced-motion: reduce)');
    const timer = setInterval(() => {
      if (reduced.matches) slide = 0;
      else if (!document.hidden && !paused) slide = (slide + 1) % items.length;
    }, 6500);
    return () => clearInterval(timer);
  });
  const themes = $derived.by(() => {
    const newest = cover.data?.items[0];
    return newest
      ? [
          {
            id: 'latest',
            shape: 'hero',
            albumName: $t('explore_latest'),
            albumThumbnailAssetId: newest.id,
            assetCount: cover.data?.total,
          },
          ...snapshots,
        ]
      : snapshots;
  });
</script>

<UserPageLayout title={latest ? $t('explore_latest') : (theme?.albumName ?? data.meta.title)}>
  {#snippet buttons()}
    {#if selected}
      <a href={Route.explore()} class="flex items-center gap-2 rounded-full px-4 py-2 text-primary hover:bg-subtle">
        <Icon icon={mdiArrowLeft} size="20" />{$t('explore')}
      </a>
    {/if}
  {/snippet}
  {#if latest}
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
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {:else}
    <div class="explore-frame">
      <div class="mosaic">
        {#each themes as item, position (item.id)}
          <a
            href={Route.explore() + '?theme=' + (item.id === 'latest' ? 'latest' : encodeURIComponent(item.albumName))}
            aria-label={item.albumName}
            class="group relative isolate overflow-hidden rounded-2xl bg-neutral-800 text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary {item.shape}"
            onmouseenter={() => (paused = item.id === 'latest')}
            onmouseleave={() => (paused = false)}
            onfocus={() => (paused = item.id === 'latest')}
            onblur={() => (paused = false)}
          >
            <div
              class="absolute inset-0 motion-safe:transition-transform motion-safe:duration-700 motion-safe:group-hover:scale-105"
            >
              {#if item.id === 'latest'}
                {#each cover.data?.items ?? [] as photo, index (photo.id)}
                  <div
                    class="absolute inset-0 motion-safe:transition-opacity motion-safe:duration-1000"
                    class:opacity-0={index !== slide}
                  >
                    {#key photo.thumbhash}<AlbumCover
                        album={{ albumName: item.albumName, albumThumbnailAssetId: photo.id }}
                        class="rounded-none"
                        preload
                      />{/key}
                  </div>
                {/each}
              {:else}
                <ExploreThemeCover
                  albumId={item.id}
                  name={item.albumName}
                  first={covers.data?.[item.id] ?? item.albumThumbnailAssetId}
                  {position}
                />
              {/if}
            </div>
            <div class="caption absolute inset-0 flex flex-col justify-end p-4 md:p-6">
              <h2 class="font-semibold tracking-wide">{item.albumName}</h2>
              <p class="mt-1 text-xs text-white/80 md:text-sm">
                {$t('collection_count', { values: { count: item.assetCount } })}
              </p>
            </div>
            {#if item.id === 'latest' && (cover.data?.items.length ?? 0) > 1}
              <div class="absolute inset-e-5 bottom-6 flex gap-1.5 motion-reduce:hidden" aria-hidden="true">
                {#each cover.data?.items ?? [] as photo, index (photo.id)}
                  <span class="h-1 w-4 rounded-full bg-white" class:opacity-40={slide !== index}></span>
                {/each}
              </div>
            {/if}
          </a>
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
