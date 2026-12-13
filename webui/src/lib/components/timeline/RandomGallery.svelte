<script lang="ts">
  import GalleryViewer from '#lib/components/shared-components/gallery-viewer/GalleryViewer.svelte';
  import AssetSelectControlBar from '#lib/components/timeline/AssetSelectControlBar.svelte';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getRandomPhotosQuery } from '#lib/queries/search.query.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { applyPhotoChanges, onPhotoChanges } from '#lib/utils/photo-refresh.svelte.ts';
  import type { AssetTypeEnum } from '@immich/sdk';
  import { ActionButton } from '@immich/ui';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  let {
    ratings,
    assetType,
    onlyFavorites = false,
  }: { ratings: (number | null)[]; assetType: AssetTypeEnum | undefined; onlyFavorites?: boolean } = $props();
  const options = $derived(getRandomPhotosQuery(ratings, { type: assetType, favorites: onlyFavorites }));
  const query = createQuery(
    () => options,
    () => queryClient,
  );
  let viewport = $state({ width: 0, height: 0 });
  let scrollTop = $state(0);
  let scrollContainer = $state<HTMLDivElement>();
  // 使用本地副本，让查看器的删除等操作不会直接改写查询缓存。

  let assets = $state([...(query.data ?? [])]);
  $effect(() => {
    assets = [...(query.data ?? [])];
    scrollTop = 0;
    scrollContainer?.scrollTo({ top: 0 });
  });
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
    queryClient.setQueryData(options.queryKey, $state.snapshot(remaining));
  });

  /** event 来自当前内部滚动容器；同步偏移供网格计算可见缩略图，无返回值。 */
  const handleScroll = (event: Event & { currentTarget: HTMLDivElement }) => {
    scrollTop = event.currentTarget.scrollTop;
  };

  /** 清除当前选择并重新抽取；请求失败保留旧照片，由全局查询处理显示错误。 */
  export const refresh = async () => {
    assetMultiSelectManager.clear();
    scrollTop = 0;
    scrollContainer?.scrollTo({ top: 0 });
    await query.refetch();
  };
</script>

<div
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
    />
    {#if !query.isPending && assets.length === 0}<p class="mt-10 text-center">{$t('no_assets_message')}</p>{/if}
  </div>
</div>

{#if assetMultiSelectManager.selectionActive}
  <AssetSelectControlBar>
    {const actions = $derived(getAssetBulkActions($t))}
    <ActionButton action={actions.AddToAlbum} />
    <ActionButton action={actions.CreateSharedLink} />
  </AssetSelectControlBar>
{/if}
