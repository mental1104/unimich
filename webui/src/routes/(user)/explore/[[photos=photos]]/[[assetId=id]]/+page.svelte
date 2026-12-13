<script lang="ts">
  import AlbumCover from '#lib/components/album-page/AlbumCover.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getExploreThemesQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { latestPhotos } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { throttle } from 'lodash-es';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import type { PageData } from './$types';

  let { data }: { data: PageData } = $props();
  const query = createQuery(getExploreThemesQuery, () => queryClient);

  const selected = $derived(page.url.searchParams.get('theme'));
  const cover = createQuery(
    () => ({
      queryKey: ['explore-latest', authManager.user.id],
      enabled: !selected,
      queryFn: ({ signal }) => latestPhotos('latestCover', signal),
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
  const themes = $derived.by(() => {
    const snapshots = query.data ?? [];
    const newest = cover.data?.items[0];
    return newest
      ? [
          {
            id: 'latest',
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
    <div class="mx-auto grid max-w-screen-2xl grid-cols-2 gap-3 p-2 md:gap-5 md:p-4 lg:grid-cols-3">
      {#each themes as item (item.id)}
        <a
          href={Route.explore() + '?theme=' + (item.id === 'latest' ? 'latest' : encodeURIComponent(item.albumName))}
          aria-label={item.albumName}
          class="group relative isolate aspect-5/4 overflow-hidden rounded-2xl bg-neutral-800 text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary lg:aspect-video"
        >
          <div
            class="absolute inset-0 motion-safe:transition-transform motion-safe:duration-500 motion-safe:group-hover:scale-105"
          >
            {#key item.id === 'latest' ? item.albumThumbnailAssetId + ':' + cover.data?.items[0]?.thumbhash : item.albumThumbnailAssetId}<AlbumCover
                album={item}
                class="rounded-none"
              />{/key}
          </div>
          <div
            class="absolute inset-0 flex flex-col justify-end bg-linear-to-t from-black/85 via-black/10 to-transparent p-4 md:p-6"
          >
            <h2 class="text-lg font-semibold md:text-2xl">{item.albumName}</h2>
            <p class="mt-1 text-sm text-white/85">{$t('collection_count', { values: { count: item.assetCount } })}</p>
          </div>
        </a>
      {/each}
    </div>
  {/if}
</UserPageLayout>
