<script lang="ts">
  import { scrollMemoryClearer } from '#lib/actions/scroll-memory.svelte.ts';
  import ActionMenuItem from '#lib/components/ActionMenuItem.svelte';
  import HeaderActionButton from '#lib/components/HeaderActionButton.svelte';
  import OnEvents from '#lib/components/OnEvents.svelte';
  import AlbumMap from '#lib/components/album-page/AlbumMap.svelte';
  import AlbumSummary from '#lib/components/album-page/AlbumSummary.svelte';
  import RatingFilter, { selectedRatings } from '#lib/components/album-page/RatingFilter.svelte';
  import ActivityStatus from '#lib/components/asset-viewer/ActivityStatus.svelte';
  import ActivityViewer from '#lib/components/asset-viewer/ActivityViewer.svelte';
  import ControlAppBar from '#lib/components/shared-components/ControlAppBar.svelte';
  import UserAvatar from '#lib/components/shared-components/UserAvatar.svelte';
  import ButtonContextMenu from '#lib/components/shared-components/context-menu/ButtonContextMenu.svelte';
  import MenuOption from '#lib/components/shared-components/context-menu/MenuOption.svelte';
  import SearchButton from '#lib/components/shared-components/search-bar/SearchButton.svelte';
  import AssetSelectControlBar from '#lib/components/timeline/AssetSelectControlBar.svelte';
  import Timeline from '#lib/components/timeline/Timeline.svelte';
  import ChangeDate from '#lib/components/timeline/actions/ChangeDateAction.svelte';
  import ChangeDescription from '#lib/components/timeline/actions/ChangeDescriptionAction.svelte';
  import ChangeLocation from '#lib/components/timeline/actions/ChangeLocationAction.svelte';
  import DeleteAssets from '#lib/components/timeline/actions/DeleteAssetsAction.svelte';
  import DownloadAction from '#lib/components/timeline/actions/DownloadAction.svelte';
  import FavoriteAction from '#lib/components/timeline/actions/FavoriteAction.svelte';
  import SelectAllAssets from '#lib/components/timeline/actions/SelectAllAction.svelte';
  import SetVisibilityAction from '#lib/components/timeline/actions/SetVisibilityAction.svelte';
  import { AlbumPageViewMode } from '#lib/constants.ts';
  import { activityManager } from '#lib/managers/activity-manager.svelte.ts';
  import { AssetMultiSelectManager, assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { TimelineManager } from '#lib/managers/timeline-manager/timeline-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import {
    deleteAlbumMutation,
    getAlbumInfoQuery,
    invalidateAlbum,
    updateAlbumInfoMutation,
  } from '#lib/queries/album.query.ts';
  import { createPreloadedQuery, executeMutation } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAlbumActions, getAlbumAssetsActions, isAlbumEditor, isAlbumOwner } from '#lib/services/album.service.ts';
  import { getGlobalActions } from '#lib/services/app.service.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { SlideshowNavigation, SlideshowState, slideshowStore } from '#lib/stores/slideshow.store.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { withAlbumScope } from '#lib/utils/album-navigation.ts';
  import { delay } from '#lib/utils/asset-utils.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { isAlbumsRoute, navigate, type AssetGridRouteSearchParams } from '#lib/utils/navigation.ts';
  import { AlbumLikeFilter, AlbumUserRole, AssetTypeEnum, AssetVisibility } from '@immich/sdk';
  import { ActionButton, CommandPaletteDefaultProvider, Icon, IconButton } from '@immich/ui';
  import {
    mdiAccountEye,
    mdiAccountEyeOutline,
    mdiArrowLeft,
    mdiDotsHorizontal,
    mdiDotsVertical,
    mdiImageOutline,
    mdiImagePlusOutline,
    mdiLink,
    mdiPlus,
    mdiPresentationPlay,
    mdiRefresh,
  } from '@mdi/js';
  import { onDestroy, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { fly } from 'svelte/transition';
  import { goto, onNavigate } from '$app/navigation';
  import { page } from '$app/state';
  import type { PageProps } from './$types';
  import AlbumDescription from './AlbumDescription.svelte';
  import AlbumTags from './AlbumTags.svelte';
  import AlbumTitle from './AlbumTitle.svelte';

  let { params }: PageProps = $props();

  const queries = {
    config: createPreloadedQuery(getUserConfigQuery),
    album: createPreloadedQuery(() => getAlbumInfoQuery(params.albumId)),
  };
  const config = $derived(queries.config.data);
  const album = $derived(queries.album.data);
  let { slideshowState, slideshowNavigation } = slideshowStore;
  let oldAt: AssetGridRouteSearchParams | null | undefined = $state();
  let viewMode: AlbumPageViewMode = $state(AlbumPageViewMode.VIEW);
  let timelineManager = $state<TimelineManager>() as TimelineManager;
  let showAlbumUsers = $derived(timelineManager?.showAssetOwners ?? false);

  const timelineMultiSelectManager = new AssetMultiSelectManager();
  const preferences = $derived(browsePreferences(`album:${params.albumId}`));
  let ratings = $derived(preferences.ratings());
  const albumRatings = $derived(
    selectedRatings(ratings)
      ?.map((value) => value ?? 0)
      .join(','),
  );

  function selectRatings(next: (number | null)[]) {
    assetMultiSelectManager.clear();
    timelineMultiSelectManager.clear();
    ratings = preferences.saveRatings(next);
  }

  let albumAssetFilter = $derived.by(() => {
    const filter = preferences.read('albumFilter');
    return (['favorite', 'mine', 'any'] as const).find((option) => option === filter) ?? ('all' as const);
  });
  let albumAssetType = $derived.by(() => {
    const media = preferences.read('media');
    return media === AssetTypeEnum.Image || media === AssetTypeEnum.Video ? media : undefined;
  });
  const isAlbumFiltered = $derived(
    albumAssetFilter !== 'all' || albumAssetType !== undefined || albumRatings !== undefined,
  );
  let wasViewing = false;

  function selectAlbumAssetType(value: AssetTypeEnum | undefined) {
    assetMultiSelectManager.clear();
    timelineMultiSelectManager.clear();
    albumAssetType = value;
    preferences.save('media', value ?? 'all');
  }

  function selectAlbumAssetFilter(value: typeof albumAssetFilter) {
    assetMultiSelectManager.clear();
    timelineMultiSelectManager.clear();
    albumAssetFilter = value;
    preferences.save('albumFilter', value);
  }

  $effect(() => {
    const viewing = assetViewerManager.isViewing;
    if (wasViewing && !viewing && isAlbumFiltered) {
      untrack(() => handlePromiseError(timelineManager.updateOptions(options, true)));
    }
    wasViewing = viewing;
  });

  const handleFavorite = async () => {
    try {
      await activityManager.toggleLike();
    } catch (error) {
      handleError(error, $t('errors.cant_change_asset_favorite'));
    }
  };

  const handleStartSlideshow = async () => {
    const asset =
      $slideshowNavigation === SlideshowNavigation.Shuffle
        ? await timelineManager.getRandomAsset()
        : timelineManager.months[0]?.timelineDays[0]?.viewerAssets[0]?.asset;
    if (asset) {
      handlePromiseError(
        assetViewerManager.setAssetId(asset.id).then(() => ($slideshowState = SlideshowState.PlaySlideshow)),
      );
    }
  };

  const handleEscape = async () => {
    timelineManager.suspendTransitions = true;
    if (viewMode === AlbumPageViewMode.SELECT_THUMBNAIL) {
      viewMode = AlbumPageViewMode.VIEW;
      return;
    }
    if (viewMode === AlbumPageViewMode.SELECT_ASSETS) {
      await handleCloseSelectAssets();
      return;
    }
    if (assetViewerManager.isViewing) {
      return;
    }
    if (assetMultiSelectManager.selectionActive) {
      assetMultiSelectManager.clear();
      return;
    }
    await goto(withAlbumScope(Route.albums(), page.url));
  };

  const refreshAlbum = () => invalidateAlbum(album.id);

  const setModeToView = async () => {
    timelineManager.suspendTransitions = true;
    viewMode = AlbumPageViewMode.VIEW;
    await navigate(
      { targetRoute: 'current', assetId: null, assetGridRouteSearchParams: { at: oldAt?.at } },
      { replace: true, forceNavigate: true },
    );
    oldAt = null;
  };

  const handleCloseSelectAssets = async () => {
    timelineMultiSelectManager.clear();
    await setModeToView();
  };

  const handleSetVisibility = (assetIds: string[]) => {
    timelineManager.removeAssets(assetIds);
    assetMultiSelectManager.clear();
  };

  const onAlbumRemoveAssets = async ({ albumIds }: { assetIds: string[]; albumIds: string[] }) => {
    if (albumIds.includes(album.id)) {
      await delay(1000);
      await refreshAlbum();
    }
  };

  const handleRemoveAssets = async (assetIds: string[]) => {
    timelineManager.removeAssets(assetIds);
    await refreshAlbum();
  };

  const handleUndoRemoveAssets = async (assets: TimelineAsset[]) => {
    timelineManager.upsertAssets(assets);
    await refreshAlbum();
  };

  const handleUpdateThumbnail = async (assetId: string) => {
    if (viewMode !== AlbumPageViewMode.SELECT_THUMBNAIL) {
      return;
    }

    await updateThumbnail(assetId);

    viewMode = AlbumPageViewMode.VIEW;
    assetMultiSelectManager.clear();
  };

  const updateThumbnailUsingCurrentSelection = async () => {
    if (assetMultiSelectManager.assets.length !== 1) {
      return;
    }

    const [firstAsset] = assetMultiSelectManager.assets;
    assetMultiSelectManager.clear();
    await updateThumbnail(firstAsset.id);
  };

  const updateThumbnail = (assetId: string) =>
    executeMutation(
      () =>
        updateAlbumInfoMutation({
          success: { toast: 'album_cover_updated' },
          error: { toast: 'errors.unable_to_update_album_cover' },
        }),
      [{ id: album.id, updateAlbumDto: { albumThumbnailAssetId: assetId } }],
    );

  onNavigate(async ({ to, shallow, type }) => {
    if (shallow && type === 'goto') return;

    if (!isAlbumsRoute(to?.route.id) && album.assetCount === 0 && !album.albumName) {
      await executeMutation(() => deleteAlbumMutation({}), [{ id: album.id }]);
    }
  });

  const albumId = $derived(album.id);

  const albumHasViewers = $derived(album.albumUsers.some(({ role }) => role === AlbumUserRole.Viewer));
  const containsEditors = $derived(album?.shared && album.albumUsers.some(({ role }) => role === AlbumUserRole.Editor));
  const albumUsers = $derived(showAlbumUsers && containsEditors ? album.albumUsers.map(({ user }) => user) : []);

  $effect(() => {
    if (!album.isActivityEnabled && activityManager.commentCount === 0) {
      assetViewerManager.closeActivityPanel();
    }
  });

  const options = $derived.by(() => {
    if (viewMode === AlbumPageViewMode.SELECT_ASSETS) {
      return {
        visibility: AssetVisibility.Timeline,
        withPartners: true,
        withStacked: true,
        timelineAlbumId: albumId,
      };
    }
    if (viewMode !== AlbumPageViewMode.VIEW) return { albumId, order: album.order };
    return {
      albumId,
      order: album.order,
      withStacked: true,
      albumRatings,
      assetType: albumAssetType,
      isFavorite: albumAssetFilter === 'favorite' ? true : undefined,
      userId: albumAssetFilter === 'favorite' ? authManager.user.id : undefined,
      albumLike:
        albumAssetFilter === 'mine'
          ? AlbumLikeFilter.Mine
          : albumAssetFilter === 'any'
            ? AlbumLikeFilter.Any
            : undefined,
    };
  });

  const isShared = $derived(viewMode !== AlbumPageViewMode.SELECT_ASSETS && album.albumUsers.length > 1);

  $effect(() => {
    if (assetViewerManager.isViewing || !isShared) {
      return;
    }

    handlePromiseError(activityManager.init(album.id));
  });

  onDestroy(() => activityManager.reset());

  const isOwned = $derived(isAlbumOwner(album));

  let showActivityStatus = $derived(
    album.albumUsers.length > 1 &&
      !assetViewerManager.isViewing &&
      (album.isActivityEnabled || activityManager.commentCount > 0),
  );
  const isEditor = $derived(isAlbumEditor(album));

  const isSelectionMode = $derived(
    viewMode === AlbumPageViewMode.SELECT_ASSETS || viewMode === AlbumPageViewMode.SELECT_THUMBNAIL,
  );
  const singleSelect = $derived(
    viewMode !== AlbumPageViewMode.SELECT_ASSETS && viewMode === AlbumPageViewMode.SELECT_THUMBNAIL,
  );
  const showArchiveIcon = $derived(viewMode !== AlbumPageViewMode.SELECT_ASSETS);
  const onSelect = ({ id }: { id: string }) => {
    if (viewMode !== AlbumPageViewMode.SELECT_ASSETS) {
      void handleUpdateThumbnail(id);
    }
  };
  const currentAssetIntersection = $derived(
    viewMode === AlbumPageViewMode.SELECT_ASSETS ? timelineMultiSelectManager : assetMultiSelectManager,
  );

  const onAlbumAddAssets = async ({ albumIds }: { albumIds: string[]; assetIds: string[] }) => {
    if (!albumIds.includes(album.id)) {
      return;
    }

    timelineMultiSelectManager.clear();
    await setModeToView();
  };

  const { Cast } = $derived(getGlobalActions($t));
  const Actions = $derived(getAlbumActions($t, album));
  const { AddAssets, Upload } = $derived(
    getAlbumAssetsActions($t, album, timelineMultiSelectManager.assets, timelineManager.albumAssets),
  );

  const Close = $derived({
    title: $t('go_back'),
    icon: mdiArrowLeft,
    onAction: handleEscape,
    $if: () => !assetViewerManager.isViewing,
    shortcuts: { key: 'Escape' },
  });
</script>

<OnEvents {onAlbumAddAssets} {onAlbumRemoveAssets} onAssetsDelete={() => refreshAlbum()} />

<CommandPaletteDefaultProvider name={$t('album')} actions={[AddAssets, Upload, Close, ...Object.values(Actions)]} />

<div
  class="flex overflow-hidden"
  {@attach scrollMemoryClearer({ routeStartsWith: withAlbumScope(Route.albums(), page.url) })}
>
  <div class="relative w-full shrink">
    <main class="relative h-dvh overflow-hidden px-2 pt-(--navbar-height) max-md:pt-(--navbar-height-md) md:px-6">
      <Timeline
        enableRouting={viewMode === AlbumPageViewMode.SELECT_ASSETS ? false : true}
        enableAssetContextMenu={viewMode === AlbumPageViewMode.VIEW}
        {album}
        {albumUsers}
        bind:timelineManager
        {options}
        assetInteraction={currentAssetIntersection}
        {isShared}
        {isSelectionMode}
        {singleSelect}
        {showArchiveIcon}
        {onSelect}
        onEscape={handleEscape}
        withStacked={true}
      >
        {#if viewMode !== AlbumPageViewMode.SELECT_ASSETS}
          {#if viewMode !== AlbumPageViewMode.SELECT_THUMBNAIL}
            <!-- ALBUM TITLE -->
            <section class="pt-8 md:pt-24">
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0 flex-1 basis-64">
                  <AlbumTitle id={album.id} albumName={album.albumName} {isEditor} />
                </div>
                <div class="ms-auto max-w-full overflow-x-auto">
                  <RatingFilter {ratings} onchange={selectRatings} />
                </div>
              </div>

              {#if album.assetCount > 0}
                <AlbumSummary {album} />
              {/if}

              <!-- ALBUM SHARING -->
              {#if album.albumUsers.length > 1 || (album.hasSharedLink && isOwned)}
                <div class="my-3 flex gap-x-1">
                  <button
                    class="flex gap-x-1"
                    type="button"
                    onclick={(event) => Actions.Options.onAction({ event, action: Actions.Options })}
                  >
                    <!-- owner & users with write access (collaborators) -->
                    {#each album.albumUsers.filter(({ role }) => role === AlbumUserRole.Editor || role === AlbumUserRole.Owner) as { user } (user.id)}
                      <UserAvatar {user} size="md" />
                    {/each}

                    <!-- display ellipsis if there are readonly users too -->
                    {#if albumHasViewers}
                      <IconButton
                        shape="round"
                        aria-label={$t('view_all_users')}
                        color="secondary"
                        size="medium"
                        icon={mdiDotsHorizontal}
                      />
                    {/if}

                    {#if album.hasSharedLink && isOwned}
                      <IconButton
                        aria-label={$t('shared_link_manage_links')}
                        color="secondary"
                        size="medium"
                        shape="round"
                        icon={mdiLink}
                      />
                    {/if}
                  </button>

                  <ActionButton action={Actions.Share} />
                </div>
              {/if}

              <AlbumDescription id={album.id} {isEditor} description={album.description} />
              <AlbumTags id={album.id} tags={album.tags ?? []} isEditor={isOwned} onUpdate={refreshAlbum} />
              <section class="my-5" aria-label={$t('album_asset_filters')}>
                <div class="flex flex-wrap items-center gap-2">
                  <SearchButton
                    checked
                    active={albumAssetFilter === 'all'}
                    onclick={() => selectAlbumAssetFilter('all')}>{$t('all')}</SearchButton
                  >
                  <SearchButton
                    checked
                    active={albumAssetFilter === 'favorite'}
                    onclick={() => selectAlbumAssetFilter('favorite')}>{$t('album_filter_favorites')}</SearchButton
                  >
                  <SearchButton
                    checked
                    active={albumAssetFilter === 'mine'}
                    onclick={() => selectAlbumAssetFilter('mine')}>{$t('album_filter_my_likes')}</SearchButton
                  >
                  <SearchButton
                    checked
                    active={albumAssetFilter === 'any'}
                    onclick={() => selectAlbumAssetFilter('any')}>{$t('album_filter_any_likes')}</SearchButton
                  >
                  {#if isAlbumFiltered}
                    <IconButton
                      icon={mdiRefresh}
                      aria-label={$t('refresh')}
                      size="small"
                      variant="ghost"
                      onclick={() => handlePromiseError(timelineManager.updateOptions(options, true))}
                    />
                    {#if timelineManager?.isInitialized}
                      <span class="text-sm text-subtle"
                        >{$t('album_filter_result_count', { values: { count: timelineManager.assetCount } })}</span
                      >
                    {/if}
                  {/if}
                </div>
                <div class="mt-3 flex flex-wrap items-center gap-2">
                  <span class="me-2 text-sm text-subtle">{$t('media_type')}</span>
                  <SearchButton
                    checked
                    active={albumAssetType === undefined}
                    onclick={() => selectAlbumAssetType(undefined)}>{$t('all')}</SearchButton
                  >
                  <SearchButton
                    checked
                    active={albumAssetType === AssetTypeEnum.Image}
                    onclick={() => selectAlbumAssetType(AssetTypeEnum.Image)}>{$t('image')}</SearchButton
                  >
                  <SearchButton
                    checked
                    active={albumAssetType === AssetTypeEnum.Video}
                    onclick={() => selectAlbumAssetType(AssetTypeEnum.Video)}>{$t('video')}</SearchButton
                  >
                </div>
              </section>
            </section>
          {/if}

          {#if album.assetCount === 0}
            <section id="empty-album" class="mt-50 flex place-content-center place-items-center">
              <div class="w-75">
                <p class="text-xs uppercase dark:text-immich-dark-fg">{$t('add_photos')}</p>
                <button
                  type="button"
                  onclick={() => (viewMode = AlbumPageViewMode.SELECT_ASSETS)}
                  class="mt-5 flex w-full place-items-center gap-6 rounded-2xl border bg-subtle p-8 text-immich-fg transition-all hover:bg-gray-100 hover:text-immich-primary dark:border-none dark:text-immich-dark-fg dark:hover:bg-gray-500/20 dark:hover:text-immich-dark-primary"
                >
                  <span class="text-primary">
                    <Icon icon={mdiPlus} size="24" />
                  </span>
                  <span class="text-lg">{$t('select_photos')}</span>
                </button>
              </div>
            </section>
          {/if}
        {/if}
      </Timeline>

      {#if showActivityStatus}
        <div class="absolute inset-e-0 bottom-0 z-2 me-12 mb-6">
          <ActivityStatus
            disabled={!album.isActivityEnabled}
            isLiked={activityManager.isLiked}
            numberOfComments={activityManager.commentCount}
            numberOfLikes={undefined}
            onFavorite={handleFavorite}
          />
        </div>
      {/if}
    </main>

    {#if assetMultiSelectManager.selectionActive}
      <AssetSelectControlBar>
        {const Actions = $derived(getAssetBulkActions($t, album))}
        <CommandPaletteDefaultProvider name={$t('assets')} actions={Object.values(Actions)} />
        <ActionButton action={Actions.CreateSharedLink} />

        <SelectAllAssets {timelineManager} assetInteraction={assetMultiSelectManager} />

        <ActionButton action={Actions.AddToAlbum} />
        {#if assetMultiSelectManager.isAllUserOwned}
          <FavoriteAction
            removeFavorite={assetMultiSelectManager.isAllFavorite}
            onFavorite={(ids, isFavorite) => {
              timelineManager.update(ids, (asset) => (asset.isFavorite = isFavorite));
              if (albumAssetFilter === 'favorite') handlePromiseError(timelineManager.updateOptions(options, true));
            }}
          />
        {/if}
        <ButtonContextMenu icon={mdiDotsVertical} title={$t('menu')} offset={{ x: 175, y: 25 }}>
          <DownloadAction menuItem filename={album.albumName} />
          {#if assetMultiSelectManager.isAllUserOwned}
            <ChangeDate menuItem />
            <ChangeDescription menuItem />
            <ChangeLocation menuItem />
            <ActionMenuItem action={Actions.Archive} />
            <ActionMenuItem action={Actions.Unarchive} />
            <SetVisibilityAction menuItem onVisibilitySet={handleSetVisibility} />
          {/if}
          {#if assetMultiSelectManager.assets.length === 1}
            <MenuOption
              text={$t('set_as_album_cover')}
              icon={mdiImageOutline}
              onClick={() => updateThumbnailUsingCurrentSelection()}
            />
          {/if}

          <ActionMenuItem action={Actions.Tag} />
          <ActionMenuItem action={Actions.RemoveFromAlbum} />
          {#if assetMultiSelectManager.isAllUserOwned}
            <DeleteAssets menuItem onAssetDelete={handleRemoveAssets} onUndoDelete={handleUndoRemoveAssets} />
          {/if}
        </ButtonContextMenu>
      </AssetSelectControlBar>
    {:else}
      {#if viewMode === AlbumPageViewMode.VIEW}
        <ControlAppBar backIcon={mdiArrowLeft} onClose={() => goto(withAlbumScope(Route.albums(), page.url))}>
          {#snippet trailing()}
            <ActionButton action={Cast} />

            {#if isEditor}
              <IconButton
                variant="ghost"
                shape="round"
                color="secondary"
                aria-label={$t('add_photos')}
                onclick={async () => {
                  timelineManager.suspendTransitions = true;
                  viewMode = AlbumPageViewMode.SELECT_ASSETS;
                  oldAt = { at: assetViewerManager.gridScrollTarget?.at };
                  await navigate(
                    { targetRoute: 'current', assetId: null, assetGridRouteSearchParams: { at: null } },
                    { replace: true },
                  );
                }}
                icon={mdiImagePlusOutline}
              />
            {/if}

            <ActionButton action={Actions.Share} />

            {#if config.map.enabled}
              <AlbumMap {album} />
            {/if}

            {#if album.assetCount > 0}
              <IconButton
                shape="round"
                variant="ghost"
                color="secondary"
                aria-label={$t('slideshow')}
                onclick={handleStartSlideshow}
                icon={mdiPresentationPlay}
              />
            {/if}
            <ActionButton action={Actions.Download} />

            {#if isOwned || album.albumUsers.length > 1}
              <ButtonContextMenu
                icon={mdiDotsVertical}
                title={$t('album_options')}
                color="secondary"
                offset={{ x: 175, y: 25 }}
              >
                {#if containsEditors}
                  <MenuOption
                    icon={showAlbumUsers ? mdiAccountEye : mdiAccountEyeOutline}
                    text={showAlbumUsers ? $t('hide_asset_owners') : $t('view_asset_owners')}
                    onClick={() => timelineManager.toggleShowAssetOwners()}
                  />
                {/if}
                <ActionMenuItem action={Actions.Options} />
                {#if isOwned && album.assetCount > 0}
                  <MenuOption
                    icon={mdiImageOutline}
                    text={$t('select_album_cover')}
                    onClick={() => (viewMode = AlbumPageViewMode.SELECT_THUMBNAIL)}
                  />
                {/if}

                <ActionMenuItem action={Actions.Delete} />
                <ActionMenuItem action={Actions.Leave} />
              </ButtonContextMenu>
            {/if}
          {/snippet}
        </ControlAppBar>
      {/if}

      {#if viewMode === AlbumPageViewMode.SELECT_ASSETS}
        <ControlAppBar onClose={handleCloseSelectAssets}>
          {#snippet leading()}
            <p class="text-lg dark:text-immich-dark-fg">
              {#if !timelineMultiSelectManager.selectionActive}
                {$t('add_to_album')}
              {:else}
                {$t('selected_count', { values: { count: timelineMultiSelectManager.assets.length } })}
              {/if}
            </p>
          {/snippet}

          {#snippet trailing()}
            <HeaderActionButton action={Upload} />
            <HeaderActionButton action={AddAssets} />
          {/snippet}
        </ControlAppBar>
      {/if}

      {#if viewMode === AlbumPageViewMode.SELECT_THUMBNAIL}
        <ControlAppBar onClose={() => (viewMode = AlbumPageViewMode.VIEW)}>
          {#snippet leading()}
            {$t('select_album_cover')}
          {/snippet}
        </ControlAppBar>
      {/if}
    {/if}
  </div>
  {#if album.albumUsers.length > 1 && album && assetViewerManager.isShowActivityPanel && authManager.authenticated && !assetViewerManager.isViewing}
    <div class="flex">
      <div
        transition:fly={{ duration: 150 }}
        id="activity-panel"
        class="z-2 w-90 overflow-y-auto transition-all md:w-115 dark:border-l dark:border-s-immich-dark-gray"
        translate="yes"
      >
        <ActivityViewer disabled={!album.isActivityEnabled} albumUsers={album.albumUsers} albumId={album.id} />
      </div>
    </div>
  {/if}
</div>

<style>
  ::placeholder {
    color: rgb(60, 60, 60);
    opacity: 0.6;
  }

  ::-ms-input-placeholder {
    /* Edge 12 -18 */
    color: white;
  }
</style>
