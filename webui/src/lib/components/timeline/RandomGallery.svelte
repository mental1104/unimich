<script lang="ts">
  import GalleryViewer from '#lib/components/shared-components/gallery-viewer/GalleryViewer.svelte';
  import AssetSelectControlBar from '#lib/components/timeline/AssetSelectControlBar.svelte';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getRandomPhotosQuery } from '#lib/queries/search.query.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { applyPhotoChanges, onPhotoChanges } from '#lib/utils/photo-refresh.svelte.ts';
  import type { AssetResponseDto, AssetTypeEnum } from '@immich/sdk';
  import { ActionButton } from '@immich/ui';
  import { createInfiniteQuery } from '@tanstack/svelte-query';
  import { untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteSet } from 'svelte/reactivity';

  let {
    ratings,
    assetType,
    onlyFavorites = false,
  }: { ratings: (number | null)[]; assetType: AssetTypeEnum | undefined; onlyFavorites?: boolean } = $props();
  const options = $derived(getRandomPhotosQuery(ratings, { type: assetType, favorites: onlyFavorites }));
  const query = createInfiniteQuery(
    () => options,
    () => queryClient,
  );
  let viewport = $state({ width: 0, height: 0 });
  let scrollTop = $state(0);
  let scrollContainer = $state<HTMLDivElement>();
  // 使用本地副本，让查看器的删除等操作不会直接改写查询缓存。

  let assets = $state<AssetResponseDto[]>([]);
  let shownSeed: number | undefined;
  let loadedPages = 0;
  const seen = new SvelteSet<string>();
  $effect(() => {
    const pages = query.data?.pages ?? [];
    const seed = pages[0]?.seed;
    if (seed !== shownSeed) {
      shownSeed = seed;
      seen.clear();
      loadedPages = 0;
      assets = [];
      scrollTop = 0;
      scrollContainer?.scrollTo({ top: 0 });
    }
    // 仅追加新页，避免已在查看器中删除的项重新出现。
    if (pages.length > loadedPages) {
      const incoming = pages.slice(loadedPages).flatMap((page) => page.items);
      loadedPages = pages.length;
      untrack(() => {
        for (const item of incoming)
          if (!seen.has(item.id)) {
            seen.add(item.id);
            assets.push(item);
          }
      });
    }
  });
  function loadMore() {
    if (query.hasNextPage && !query.isFetching) void query.fetchNextPage();
  }
  // 保留当前随机批次和顺序，只移除不再符合星级的照片。
  onPhotoChanges((changes) => {
    applyPhotoChanges(assets, changes);
    const remaining = assets.filter(({ id }) => {
      const change = changes.get(id);
      const rating = change?.rating;
      const unfavorited = onlyFavorites && change?.isFavorite === false;
      if (!unfavorited && (rating === undefined || ratings.length === 0 || ratings.includes(rating))) return true;
      assetMultiSelectManager.removeAssetFromMultiselectGroup(id);
      return false;
    });
    assets = remaining;
    const keep = new Set(remaining.map((item) => item.id));
    queryClient.setQueryData(
      options.queryKey,
      (old) =>
        old && {
          ...old,
          pages: old.pages.map((page) => ({ ...page, items: page.items.filter((item) => keep.has(item.id)) })),
        },
    );
  });

  /** event 来自当前内部滚动容器；同步偏移供网格计算可见缩略图，无返回值。 */
  const handleScroll = (event: Event & { currentTarget: HTMLDivElement }) => {
    scrollTop = event.currentTarget.scrollTop;
  };

  /** 重新随机仅取新一轮的首屏。 */
  export const refresh = async () => {
    assetMultiSelectManager.clear();
    scrollTop = 0;
    scrollContainer?.scrollTo({ top: 0 });
    await queryClient.resetQueries({ queryKey: options.queryKey, exact: true });
  };
</script>

<div
  data-testid="random-scroll"
  class="h-full overflow-y-auto"
  bind:this={scrollContainer}
  bind:clientHeight={viewport.height}
  onscroll={handleScroll}
>
  <div bind:clientWidth={viewport.width}>
    <GalleryViewer
      enableAssetContextMenu
      bind:assets
      assetInteraction={assetMultiSelectManager}
      {viewport}
      {scrollTop}
      onReload={refresh}
      onEndReached={loadMore}
    />
    {#if query.isError}
      <button
        type="button"
        class="mx-auto block p-4"
        onclick={() => (query.isFetchNextPageError ? loadMore() : refresh())}>{$t('retry')}</button
      >
    {:else if !query.isPending && assets.length === 0}<p class="mt-10 text-center">{$t('no_assets_message')}</p>{/if}
  </div>
</div>

{#if assetMultiSelectManager.selectionActive}
  <AssetSelectControlBar>
    {const actions = $derived(getAssetBulkActions($t))}
    <ActionButton action={actions.AddToAlbum} />
    <ActionButton action={actions.CreateSharedLink} />
  </AssetSelectControlBar>
{/if}
