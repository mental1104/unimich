<script lang="ts">
  import ActionMenuItem from '#lib/components/ActionMenuItem.svelte';
  import RatingFilter from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import EmptyPlaceholder from '#lib/components/shared-components/EmptyPlaceholder.svelte';
  import ButtonContextMenu from '#lib/components/shared-components/context-menu/ButtonContextMenu.svelte';
  import AssetSelectControlBar from '#lib/components/timeline/AssetSelectControlBar.svelte';
  import RandomGallery from '#lib/components/timeline/RandomGallery.svelte';
  import Timeline from '#lib/components/timeline/Timeline.svelte';
  import ChangeDate from '#lib/components/timeline/actions/ChangeDateAction.svelte';
  import ChangeDescription from '#lib/components/timeline/actions/ChangeDescriptionAction.svelte';
  import ChangeLocation from '#lib/components/timeline/actions/ChangeLocationAction.svelte';
  import DeleteAssets from '#lib/components/timeline/actions/DeleteAssetsAction.svelte';
  import DownloadAction from '#lib/components/timeline/actions/DownloadAction.svelte';
  import FavoriteAction from '#lib/components/timeline/actions/FavoriteAction.svelte';
  import LinkLivePhotoAction from '#lib/components/timeline/actions/LinkLivePhotoAction.svelte';
  import SelectAllAssets from '#lib/components/timeline/actions/SelectAllAction.svelte';
  import SetVisibilityAction from '#lib/components/timeline/actions/SetVisibilityAction.svelte';
  import { AssetAction } from '#lib/constants.ts';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { TimelineManager } from '#lib/managers/timeline-manager/timeline-manager.svelte.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { getStackBulkActions } from '#lib/services/stack.service.ts';
  import { type OnLink, type OnUnlink } from '#lib/utils/actions.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { encodeRatings } from '#lib/utils/browse-ratings.ts';
  import { openFileUploadDialog } from '#lib/utils/file-uploader.ts';
  import { AssetOrder, AssetTypeEnum, AssetVisibility } from '@immich/sdk';
  import { ActionButton, CommandPaletteDefaultProvider, Icon } from '@immich/ui';
  import { mdiDotsVertical, mdiHeart, mdiHeartOutline, mdiImageMultipleOutline, mdiShuffleVariant } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  /** assetType 限定当前媒体入口；title 为可选的本地化页面标题。 */
  interface Props {
    assetType: AssetTypeEnum;
    title?: string;
  }
  let { assetType: initialType, title }: Props = $props();
  const main = $derived(initialType === AssetTypeEnum.Image);
  const preferences = $derived(browsePreferences(main ? 'photos' : 'videos'));
  let sort = $derived(main ? preferences.read('sort') : null);
  const random = $derived(sort === 'random');
  let gallery = $state<RandomGallery>();
  function changeSort(value: string) {
    sort = value;
    preferences.save('sort', value);
    const url = new URL(page.url.href);
    if (url.searchParams.has('at')) {
      url.searchParams.delete('at');
      void goto(url, { replace: true, reset: false });
    }
  }
  let savedMedia = $derived(preferences.read('media'));
  let savedFavorites = $derived(preferences.read('favorites'));
  const media = $derived(main ? (page.url.searchParams.get('media') ?? savedMedia) : 'video');
  const assetType = $derived(
    media === 'video' ? AssetTypeEnum.Video : media === 'all' ? undefined : AssetTypeEnum.Image,
  );
  const onlyFavorites = $derived(main && (page.url.searchParams.get('favorites') ?? savedFavorites) === '1');
  function setFilter(key: 'media' | 'favorites', value: string | undefined) {
    preferences.save(key, value ?? '');
    if (key === 'media') savedMedia = value ?? null;
    else savedFavorites = value ?? null;
    const url = new URL(page.url.href);
    if (value) url.searchParams.set(key, value);
    else url.searchParams.delete(key);
    url.searchParams.delete('at');
    return goto(url, { replace: true, reset: false });
  }

  let timelineManager = $state<TimelineManager>() as TimelineManager;
  let sceneStacks = $derived(preferences.read('sceneStacks') !== 'false');
  function changeSceneStacks(event: Event) {
    sceneStacks = (event.currentTarget as HTMLInputElement).checked;
    preferences.save('sceneStacks', String(sceneStacks));
  }
  // 在查询层限制媒体类型，使计数、分页、全选与查看器导航使用相同范围。
  let ratings = $derived(preferences.ratings());
  const options = $derived({
    order: sort === 'oldest' ? AssetOrder.Asc : undefined,
    ratings: encodeRatings(ratings),
    visibility: onlyFavorites ? undefined : AssetVisibility.Timeline,
    isFavorite: onlyFavorites || undefined,
    withStacked: true,
    withPartners: !onlyFavorites || undefined,
    assetType,
    sceneStacks: sceneStacks && assetType === AssetTypeEnum.Image,
  });

  let selectedAssets = $derived(assetMultiSelectManager.assets);
  let isLinkActionAvailable = $derived.by(() => {
    const isLivePhoto = selectedAssets.length === 1 && !!selectedAssets[0].livePhotoVideoId;
    const isLivePhotoCandidate =
      selectedAssets.length === 2 &&
      selectedAssets.some((asset) => asset.isImage) &&
      selectedAssets.some((asset) => asset.isVideo);

    return assetMultiSelectManager.isAllUserOwned && (isLivePhoto || isLivePhotoCandidate);
  });

  /** 关闭批量选择；查看器打开时交由查看器处理 Escape，无返回值。 */
  const handleEscape = () => {
    if (assetViewerManager.isViewing) {
      return;
    }
    if (assetMultiSelectManager.selectionActive) {
      assetMultiSelectManager.clear();
      return;
    }
  };

  /** still 为关联后的照片，motion 为隐藏的视频；同步本页显示，不再次写入资产。 */
  const handleLink: OnLink = ({ still, motion }) => {
    timelineManager.removeAssets([motion.id]);
    timelineManager.upsertAssets([still]);
  };

  /** still 和 motion 为解除关联后的资产；由当前媒体筛选决定接纳哪些资产。 */
  const handleUnlink: OnUnlink = ({ still, motion }) => {
    // 照片页解除实况关联后，独立视频交给视频页展示。
    if (assetType !== AssetTypeEnum.Image) {
      timelineManager.upsertAssets([motion]);
    }
    timelineManager.upsertAssets([still]);
  };

  /** assetIds 为已改变可见性的资产 ID；从本页移除并结束选择，无返回值。 */
  const handleSetVisibility = (assetIds: string[]) => {
    timelineManager.removeAssets(assetIds);
    assetMultiSelectManager.clear();
  };
</script>

{#snippet sceneStackButton()}
  <label class="flex shrink-0 cursor-pointer items-center gap-2 px-3 text-sm">
    <input
      type="checkbox"
      checked={sceneStacks}
      onchange={changeSceneStacks}
      disabled={assetMultiSelectManager.selectionActive}
    />
    <Icon icon={mdiImageMultipleOutline} size="18" />
    {$t('scene_stacks')}
  </label>
{/snippet}

<UserPageLayout {title} hideNavbar={assetMultiSelectManager.selectionActive} scrollbar={false}>
  {#snippet buttons()}
    <div class="flex min-w-0 items-center gap-2">
      <div class="flex min-w-0 items-center gap-2 overflow-x-auto">
        {#if main}
          <div
            role="group"
            aria-label={$t('media_type')}
            class="flex shrink-0 items-center gap-0.5 rounded-full bg-gray-100 p-1 text-sm dark:bg-gray-800"
          >
            {#each [{ value: undefined, label: $t('photos') }, { value: 'video', label: $t('videos') }, { value: 'all', label: $t('all') }] as item (item.label)}
              <button
                type="button"
                aria-pressed={item.value === (media === 'all' || media === 'video' ? media : undefined)}
                class="h-8 rounded-full px-3 hover:bg-immich-primary/10 aria-pressed:bg-immich-primary aria-pressed:text-white dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg"
                onclick={() => setFilter('media', item.value)}>{item.label}</button
              >
            {/each}
          </div>
          <button
            type="button"
            class="flex h-10 shrink-0 items-center gap-1 rounded-full bg-gray-100 px-3 text-sm hover:bg-immich-primary/10 aria-pressed:bg-immich-primary aria-pressed:text-white dark:bg-gray-800 dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg"
            aria-pressed={onlyFavorites}
            aria-label={$t('only_favorites')}
            title={$t('only_favorites')}
            onclick={() => setFilter('favorites', onlyFavorites ? undefined : '1')}
          >
            <Icon icon={onlyFavorites ? mdiHeart : mdiHeartOutline} size="18" /><span class="hidden xl:inline"
              >{$t('only_favorites')}</span
            ></button
          >
        {/if}
        <RatingFilter {ratings} onchange={(next) => (ratings = preferences.saveRatings(next))} />
        {#if !random && assetType === AssetTypeEnum.Image}{@render sceneStackButton()}{/if}
      </div>
      {#if main}
        {#if random}
          <button
            type="button"
            disabled={assetMultiSelectManager.selectionActive}
            aria-label={$t('shuffle_photos')}
            title={$t('shuffle_photos')}
            class="shrink-0 rounded-full p-2 text-primary hover:bg-subtle"
            onclick={() => gallery?.refresh()}><Icon icon={mdiShuffleVariant} size="20" /></button
          >
        {/if}
        <select
          aria-label={$t('display_order')}
          title={$t('display_order')}
          class="h-10 shrink-0 rounded-full bg-gray-100 px-3 text-sm dark:bg-gray-800"
          disabled={assetMultiSelectManager.selectionActive}
          value={random ? 'random' : sort === 'oldest' ? 'oldest' : 'latest'}
          onchange={(event) => changeSort(event.currentTarget.value)}
        >
          <option value="latest">{$t('newest_first')}</option>
          <option value="oldest">{$t('oldest_first')}</option>
          <option value="random">{$t('shuffle')}</option>
        </select>
      {/if}
    </div>
  {/snippet}
  {#if random}
    <RandomGallery bind:this={gallery} {ratings} {assetType} {onlyFavorites} />
  {:else}
    {#key sort}
      <Timeline
        enableRouting={true}
        enableAssetContextMenu={main}
        bind:timelineManager
        {options}
        assetInteraction={assetMultiSelectManager}
        removeAction={AssetAction.ARCHIVE}
        onEscape={handleEscape}
        withStacked
      >
        {#snippet empty()}
          <EmptyPlaceholder
            text={$t('no_assets_message')}
            onClick={() => openFileUploadDialog()}
            class="mx-auto mt-10"
          />
        {/snippet}
      </Timeline>
    {/key}
  {/if}
</UserPageLayout>

{#if !random && assetMultiSelectManager.selectionActive}
  <AssetSelectControlBar>
    {const Actions = $derived(getAssetBulkActions($t))}
    {const StackActions = $derived(getStackBulkActions($t))}
    <CommandPaletteDefaultProvider name={$t('assets')} actions={Object.values(Actions)} />

    <ActionButton action={Actions.CreateSharedLink} />
    <SelectAllAssets {timelineManager} assetInteraction={assetMultiSelectManager} />
    <ActionButton action={Actions.AddToAlbum} />

    {#if assetMultiSelectManager.isAllUserOwned}
      <FavoriteAction
        removeFavorite={assetMultiSelectManager.isAllFavorite}
        onFavorite={(ids, isFavorite) => {
          if (onlyFavorites && !isFavorite) timelineManager.removeAssets(ids);
          else timelineManager.update(ids, (asset) => (asset.isFavorite = isFavorite));
        }}
      />

      <ButtonContextMenu icon={mdiDotsVertical} title={$t('menu')}>
        <DownloadAction menuItem />
        <ActionMenuItem action={StackActions.Stack} />
        <ActionMenuItem action={StackActions.Unstack} />
        {#if isLinkActionAvailable}
          <LinkLivePhotoAction
            menuItem
            unlink={assetMultiSelectManager.assets.length === 1}
            onLink={handleLink}
            onUnlink={handleUnlink}
          />
        {/if}
        <ChangeDate menuItem />
        <ChangeDescription menuItem />
        <ChangeLocation menuItem />
        <ActionMenuItem action={Actions.Archive} />
        <ActionMenuItem action={Actions.Unarchive} />
        <ActionMenuItem action={Actions.Tag} />
        <DeleteAssets
          menuItem
          onAssetDelete={(assetIds) => timelineManager.removeAssets(assetIds)}
          onUndoDelete={(assets) => timelineManager.upsertAssets(assets)}
        />
        <SetVisibilityAction menuItem onVisibilitySet={handleSetVisibility} />
        <hr />
        <ActionMenuItem action={Actions.RegenerateThumbnailJob} />
        <ActionMenuItem action={Actions.RefreshMetadataJob} />
        <ActionMenuItem action={Actions.TranscodeVideoJob} />
      </ButtonContextMenu>
    {:else}
      <DownloadAction />
    {/if}
  </AssetSelectControlBar>
{/if}
