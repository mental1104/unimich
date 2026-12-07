<script lang="ts">
  import ActionMenuItem from '#lib/components/ActionMenuItem.svelte';
  import OnEvents from '#lib/components/OnEvents.svelte';
  import type { Action } from '#lib/components/asset-viewer/actions/action.ts';
  import ControlAppBar from '#lib/components/shared-components/ControlAppBar.svelte';
  import ButtonContextMenu from '#lib/components/shared-components/context-menu/ButtonContextMenu.svelte';
  import GalleryViewer from '#lib/components/shared-components/gallery-viewer/GalleryViewer.svelte';
  import SearchBar from '#lib/components/shared-components/search-bar/SearchBar.svelte';
  import AssetSelectControlBar from '#lib/components/timeline/AssetSelectControlBar.svelte';
  import ChangeDate from '#lib/components/timeline/actions/ChangeDateAction.svelte';
  import ChangeDescription from '#lib/components/timeline/actions/ChangeDescriptionAction.svelte';
  import ChangeLocation from '#lib/components/timeline/actions/ChangeLocationAction.svelte';
  import DeleteAssets from '#lib/components/timeline/actions/DeleteAssetsAction.svelte';
  import DownloadAction from '#lib/components/timeline/actions/DownloadAction.svelte';
  import FavoriteAction from '#lib/components/timeline/actions/FavoriteAction.svelte';
  import SetVisibilityAction from '#lib/components/timeline/actions/SetVisibilityAction.svelte';
  import { AssetAction, QueryParameter } from '#lib/constants.ts';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import type { TimelineAsset, Viewport } from '#lib/managers/timeline-manager/types.ts';
  import SearchResultAlbumModal from '#lib/modals/SearchResultAlbumModal.svelte';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { lang, locale } from '#lib/stores/preferences.store.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { selectedDeviceLabel } from '#lib/utils/capture-devices.ts';
  import { parseUtcDate } from '#lib/utils/date-time.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { isAlbumsRoute, isPeopleRoute } from '#lib/utils/navigation.ts';
  import { toTimelineAsset } from '#lib/utils/timeline-util.ts';
  import {
    AssetVisibility,
    createAlbum,
    getPerson,
    getTagById,
    searchAssets,
    searchSmart,
    type AlbumResponseDto,
    type AssetResponseDto,
    type MetadataSearchDto,
    type SmartSearchDto,
  } from '@immich/sdk';
  import {
    ActionButton,
    CommandPaletteDefaultProvider,
    Icon,
    IconButton,
    LoadingSpinner,
    modalManager,
    toastManager,
  } from '@immich/ui';
  import {
    mdiArrowLeft,
    mdiClose,
    mdiDotsVertical,
    mdiImageOffOutline,
    mdiPlusBoxOutline,
    mdiSelectAll,
  } from '@mdi/js';
  import { onMount, tick, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { afterNavigate, goto } from '$app/navigation';
  import { page } from '$app/state';

  /** 嵌入模式只展示照片；条件来自自有规则，不显示筛选标签或独立搜索工具栏。 */
  type Props = { embedded?: boolean; searchTerms?: MetadataSearchDto | SmartSearchDto };
  let { embedded = false, searchTerms }: Props = $props();

  const query = createPreloadedQuery(getUserConfigQuery);
  const config = $derived(query.data);

  const viewport: Viewport = $state({ width: 0, height: 0 });
  let searchResultsElement: HTMLElement | undefined = $state();

  // The GalleryViewer pushes it's own history state, which causes weird
  // behavior for history.back(). To prevent that we store the previous page
  // manually and navigate back to that.
  let previousRoute = $state<string>(Route.explore());

  let nextPage = $state(1);
  let searchResultAlbums: AlbumResponseDto[] = $state([]);
  let searchResultAssets: AssetResponseDto[] = $state([]);
  let allSearchResultAssets: AssetResponseDto[] = $state([]);
  let stackAssetIds = $derived(new Set(allSearchResultAssets.map(({ id }) => id)));
  let isLoading = $state(true);
  let scrollY = $state(0);
  let embeddedScrollTop = $state(0);
  let scrollYHistory = 0;

  type SearchTerms = MetadataSearchDto & Pick<SmartSearchDto, 'query' | 'queryAssetId'>;

  const withTimelineVisibility = <T extends MetadataSearchDto | SmartSearchDto>(dto: T): T => {
    if (!dto.filter) {
      return { visibility: AssetVisibility.Timeline, ...dto } as T;
    }

    const { visibility, ...searchDto } = dto;
    return {
      ...searchDto,
      filter: {
        ...dto.filter,
        visibility: dto.filter.visibility ?? { eq: visibility ?? AssetVisibility.Timeline },
      },
    } as T;
  };
  let searchQuery = $derived(page.url.searchParams.get(QueryParameter.QUERY));
  let terms = $derived<SearchTerms>(searchTerms ?? (searchQuery ? JSON.parse(searchQuery) : {}));
  let searchTermKeys = $derived(getObjectKeys(terms));

  $effect(() => {
    // we want this to *only* be reactive on `terms`
    // eslint-disable-next-line @typescript-eslint/no-unused-expressions
    terms;
    untrack(() => handlePromiseError(onSearchQueryUpdate()));
  });

  $effect(() => {
    if (scrollY) {
      scrollYHistory = scrollY;
    }
  });

  afterNavigate(({ from, shallow, type }) => {
    if (shallow && type === 'goto') return;

    // Prevent setting previousRoute to the current page.
    if (from?.url && from.route.id !== page.route.id) {
      previousRoute = from.url.href;
    }
    const route = from?.route?.id;

    if (isPeopleRoute(route)) {
      previousRoute = Route.photos();
    }

    if (isAlbumsRoute(route)) {
      previousRoute = Route.explore();
    }

    tick()
      .then(() => {
        window.scrollTo(0, scrollYHistory);
      })
      .catch(() => {
        // do nothing
      });
  });

  const onAssetDelete = (assetIds: string[]) => {
    assetMultiSelectManager.clear();
    const assetIdSet = new Set(assetIds);
    allSearchResultAssets = allSearchResultAssets.filter((asset) => !assetIdSet.has(asset.id));
    searchResultAssets = collapseStackedAssets(allSearchResultAssets);
  };

  const collapseStackedAssets = (assets: AssetResponseDto[]): AssetResponseDto[] => {
    const collapsed: AssetResponseDto[] = [];
    const stackIndexes = new Map<string, number>();
    const stackCounts = new Map<string, number>();

    for (const asset of assets) {
      const stackId = asset.stack?.id;
      if (!stackId) {
        collapsed.push(asset);
        continue;
      }

      stackCounts.set(stackId, (stackCounts.get(stackId) ?? 0) + 1);

      const existingIndex = stackIndexes.get(stackId);
      if (existingIndex === undefined) {
        stackIndexes.set(stackId, collapsed.length);
        collapsed.push(asset);
      } else if (asset.id === asset.stack?.primaryAssetId) {
        collapsed[existingIndex] = asset;
      }
    }

    return collapsed.map((asset) => {
      const stackId = asset.stack?.id;
      const assetCount = stackId ? stackCounts.get(stackId) : undefined;
      return asset.stack && assetCount ? { ...asset, stack: { ...asset.stack, assetCount } } : asset;
    });
  };

  const handleArchive = (assetIds: string[], visibility: AssetVisibility) => {
    assetMultiSelectManager.clear();
    const expectedVisibility = terms.visibility ?? AssetVisibility.Timeline;
    if (visibility !== expectedVisibility) {
      onAssetDelete(assetIds);
      return;
    }

    const assetIdSet = new Set(assetIds);
    allSearchResultAssets = allSearchResultAssets.map((asset) =>
      assetIdSet.has(asset.id) ? { ...asset, visibility, isArchived: visibility === AssetVisibility.Archive } : asset,
    );
    searchResultAssets = collapseStackedAssets(allSearchResultAssets);
  };

  const handleSetVisibility = (assetIds: string[]) => {
    assetMultiSelectManager.clear();
    onAssetDelete(assetIds);
  };

  const handleViewerAction = (action: Action) => {
    if (
      action.type === AssetAction.ARCHIVE ||
      action.type === AssetAction.DELETE ||
      action.type === AssetAction.TRASH
    ) {
      onAssetDelete([action.asset.id]);
    }
  };

  const handleSelectAll = () => {
    assetMultiSelectManager.selectAssets(searchResultAssets.map((asset) => toTimelineAsset(asset)));
  };

  const getSelectedSearchAssetIdsForAlbum = (): string[] => {
    const assetIds = new Set<string>();

    for (const selectedAsset of assetMultiSelectManager.assets) {
      const result = searchResultAssets.find(({ id }) => id === selectedAsset.id);
      if (!result) {
        continue;
      }

      const stackId = result.stack?.id;
      if (!stackId) {
        assetIds.add(result.id);
        continue;
      }

      // Search results contain only matching stack members, so expanding from
      // this list keeps album additions consistent with the visible results.
      for (const stackAsset of allSearchResultAssets) {
        if (stackAsset.stack?.id === stackId) {
          assetIds.add(stackAsset.id);
        }
      }
    }

    return [...assetIds];
  };

  const createAlbumFromSearchResults = async (albumName: string): Promise<boolean> => {
    const searchTerms = { ...terms };
    const smartSearch =
      ('query' in searchTerms || 'queryAssetId' in searchTerms) && config.machineLearning.clip.enabled;
    const assetIds: string[] = [];
    const seenAssetIds: Record<string, true> = Object.create(null);
    let pageNumber = 1;

    try {
      while (pageNumber > 0) {
        const searchDto: SearchTerms = { ...searchTerms, page: pageNumber, withExif: false };
        const { assets } = smartSearch
          ? await searchSmart({
              smartSearchDto: withTimelineVisibility({ ...searchDto, language: $lang }),
            })
          : await searchAssets({ metadataSearchDto: withTimelineVisibility(searchDto) });

        for (const asset of assets.items) {
          if (seenAssetIds[asset.id]) {
            continue;
          }

          seenAssetIds[asset.id] = true;
          assetIds.push(asset.id);
        }

        pageNumber = Number(assets.nextPage) || 0;
      }

      if (assetIds.length === 0) {
        toastManager.info($t('no_results'));
        return false;
      }

      const album = await createAlbum({ createAlbumDto: { albumName, assetIds } });
      eventManager.emit('AlbumCreate', album);
      await goto(Route.viewAlbum(album));
      return true;
    } catch (error) {
      handleError(error, $t('errors.failed_to_create_album'));
      return false;
    }
  };

  const openCreateAlbumFromSearch = () =>
    modalManager.show(SearchResultAlbumModal, { onCreate: createAlbumFromSearchResults });

  async function onSearchQueryUpdate() {
    assetMultiSelectManager.clear();
    nextPage = 1;
    searchResultAssets = [];
    allSearchResultAssets = [];
    searchResultAlbums = [];
    await loadNextPage(true);
  }

  export const loadNextPage = async (force?: boolean) => {
    if (!nextPage || (isLoading && !force)) {
      return;
    }
    isLoading = true;

    const searchDto: SearchTerms = {
      page: nextPage,
      withExif: true,
      ...terms,
    };

    try {
      const { albums, assets } =
        ('query' in searchDto || 'queryAssetId' in searchDto) && config.machineLearning.clip.enabled
          ? await searchSmart({
              smartSearchDto: withTimelineVisibility({ ...searchDto, language: $lang }),
            })
          : await searchAssets({ metadataSearchDto: withTimelineVisibility(searchDto) });

      searchResultAlbums.push(...albums.items);
      allSearchResultAssets.push(...assets.items);
      searchResultAssets = collapseStackedAssets(allSearchResultAssets);

      nextPage = Number(assets.nextPage) || 0;
    } catch (error) {
      handleError(error, $t('loading_search_results_failed'));
    } finally {
      isLoading = false;
    }
  };

  function getHumanReadableDate(dateString: string) {
    const date = parseUtcDate(dateString).startOf('day');
    return date.toLocaleString(
      {
        year: 'numeric',
        month: 'long',
        day: 'numeric',
      },
      { locale: $locale },
    );
  }

  /** 将搜索参数名转换为筛选标签；key 为查询字段，返回当前语言的标题或原字段名。 */
  function getHumanReadableSearchKey(key: keyof SearchTerms): string {
    const keyMap: Partial<Record<keyof SearchTerms, string>> = {
      takenAfter: $t('start_date'),
      takenBefore: $t('end_date'),
      visibility: $t('in_archive'),
      isFavorite: $t('favorite'),
      isPanorama: $t('panorama'),
      isPhoneVideo: $t('phone_videos'),
      isScreenshot: $t('screenshots'),
      resolution: $t('resolution'),
      isNintendo3dsScreenshot: $t('3ds_screenshots'),
      isSwitchScreenshot: $t('switch_screenshots'),
      isSteamScreenshot: $t('steam_screenshots'),
      isDeltaScreenshot: $t('delta_screenshots'),
      isNotInAlbum: $t('not_in_any_album'),
      isInAlbum: $t('search_filter_display_option_in_album'),
      orientation: $t('orientation'),
      type: $t('media_type'),
      query: $t('context'),
      city: $t('city'),
      country: $t('country'),
      state: $t('state'),
      deviceModels: $t('capture_device'),
      make: $t('camera_brand'),
      model: $t('camera_model'),
      lensModel: $t('lens_model'),
      personIds: $t('people'),
      tagIds: $t('tags'),
      originalFileName: $t('file_name_text'),
      originalPath: $t('full_path_or_folder'),
      description: $t('description'),
      queryAssetId: $t('query_asset_id'),
      ocr: $t('ocr'),
      filter: '曝光条件',
    };
    return keyMap[key] || key;
  }

  function getExifFilterSummary(filter: Record<string, Record<string, number>>) {
    const labels: Record<string, string> = { iso: 'ISO', fNumber: '光圈', exposureTime: '快门', focalLength: '焦段' };
    const operators: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤', eq: '=' };
    return Object.entries(filter)
      .flatMap(([field, conditions]) =>
        Object.entries(conditions).map(
          ([operator, value]) =>
            `${labels[field] ?? field} ${operators[operator] ?? operator} ${value}${field === 'focalLength' ? ' mm' : field === 'exposureTime' ? ' 秒' : ''}`,
        ),
      )
      .join(' · ');
  }

  async function getPersonName(personIds: string[]) {
    const personNames = await Promise.all(
      personIds.map(async (personId) => {
        const person = await getPerson({ id: personId });

        if (person.name === '') {
          return $t('no_name');
        }

        return person.name;
      }),
    );

    return personNames.join(', ');
  }

  async function getTagNames(tagIds: string[] | null) {
    if (tagIds === null) {
      return $t('untagged');
    }
    const tagNames = await Promise.all(
      tagIds.map(async (tagId) => {
        const tag = await getTagById({ id: tagId });

        return tag.value;
      }),
    );

    return tagNames.join(', ');
  }

  const onAlbumAddAssets = ({ assetIds }: { assetIds: string[] }) => {
    assetMultiSelectManager.clear();

    if (terms.isNotInAlbum) {
      const assetIdSet = new Set(assetIds);
      allSearchResultAssets = allSearchResultAssets.filter((asset) => !assetIdSet.has(asset.id));
      searchResultAssets = collapseStackedAssets(allSearchResultAssets);
    }
  };

  const onAssetsArchive = (assetIds: string[]) => handleArchive(assetIds, AssetVisibility.Archive);
  const onAssetsUnarchive = (assets: TimelineAsset[]) =>
    handleArchive(
      assets.map(({ id }) => id),
      AssetVisibility.Timeline,
    );

  function getObjectKeys<T extends object>(obj: T): (keyof T)[] {
    return Object.keys(obj) as (keyof T)[];
  }

  function removeFilter(key: keyof SearchTerms) {
    delete terms[key];
    assetMultiSelectManager.clear();
    void goto(Route.search(terms));
    searchManager.setQuery(terms);
  }

  onMount(() => {
    if (!embedded) {
      searchManager.setQuery(terms);
      return;
    }
    // 规则照片位于首页同款内部滚动区；虚拟网格必须读取该滚动位置，不能依赖window。
    const scroller = searchResultsElement?.closest<HTMLElement>('.immich-scrollbar');
    if (!scroller) return;
    /** 同步内部容器的像素偏移，保持离屏照片和分页触发随用户滚动更新。 */
    const updateScroll = () => {
      embeddedScrollTop = scroller.scrollTop;
    };
    scroller.scrollTop = 0;
    updateScroll();
    scroller.addEventListener('scroll', updateScroll, { passive: true });
    return () => scroller.removeEventListener('scroll', updateScroll);
  });
</script>

<svelte:window bind:scrollY />
<OnEvents {onAlbumAddAssets} {onAssetsArchive} {onAssetsUnarchive} />

{#if !embedded && searchTermKeys.length > 0}
  <section id="search-chips" class="mx-auto mt-24 w-full max-w-7xl px-4 sm:px-8 lg:px-12">
    <div class="flex w-full flex-wrap place-content-center place-items-center gap-2.5 sm:gap-3">
      {#each searchTermKeys as searchKey (searchKey)}
        {const value = $derived(terms[searchKey])}
        <div
          class="inline-flex max-w-full items-center rounded-full bg-primary/10 py-1 ps-1 pe-1 text-xs text-primary ring-1 ring-primary/15 transition-shadow hover:ring-primary/25 dark:bg-immich-dark-primary/15 dark:text-immich-dark-primary dark:ring-immich-dark-primary/20 dark:hover:ring-immich-dark-primary/30"
        >
          <span
            class="shrink-0 rounded-full bg-primary px-3 py-1.5 font-medium text-light dark:bg-immich-dark-primary dark:text-immich-dark-gray"
          >
            {getHumanReadableSearchKey(searchKey as keyof SearchTerms)}
          </span>

          {#if value !== true && searchKey !== 'isInAlbum' && searchKey !== 'isNotInAlbum'}
            <span class="max-w-[min(36rem,55vw)] min-w-0 truncate px-3 py-1.5 text-immich-fg dark:text-immich-dark-fg">
              {#if (searchKey === 'takenAfter' || searchKey === 'takenBefore') && typeof value === 'string'}
                {getHumanReadableDate(value)}
              {:else if searchKey === 'orientation' && (value === 'landscape' || value === 'portrait')}
                {$t(value)}
              {:else if searchKey === 'deviceModels' && Array.isArray(value)}
                {selectedDeviceLabel(value)}
              {:else if searchKey === 'personIds' && Array.isArray(value)}
                {#await getPersonName(value) then personName}
                  {personName}
                {/await}
              {:else if searchKey === 'tagIds' && (Array.isArray(value) || value === null)}
                {#await getTagNames(value) then tagNames}
                  {tagNames}
                {/await}
              {:else if searchKey === 'rating'}
                {$t('rating_count', { values: { count: value ?? 0 } })}
              {:else if searchKey === 'filter' && typeof value === 'object' && value !== null}
                {getExifFilterSummary(value as unknown as Record<string, Record<string, number>>)}
              {:else if value === null || value === ''}
                {$t('unknown')}
              {:else}
                {value}
              {/if}
            </span>
          {/if}

          <button
            type="button"
            class="ms-0.5 flex size-7 shrink-0 items-center justify-center rounded-full text-primary outline-offset-2 outline-immich-primary transition-colors hover:bg-primary/15 focus-visible:outline-2 dark:text-immich-dark-primary dark:outline-immich-dark-primary dark:hover:bg-immich-dark-primary/20"
            aria-label={$t('remove_filter')}
            title={$t('remove_filter')}
            onclick={() => removeFilter(searchKey)}
          >
            <Icon icon={mdiClose} size="14" />
          </button>
        </div>
      {/each}
    </div>
  </section>
{/if}

<section
  class="m-4 mb-12 max-h-screen bg-immich-bg dark:bg-immich-dark-bg"
  bind:clientHeight={viewport.height}
  bind:clientWidth={viewport.width}
  bind:this={searchResultsElement}
>
  <section id="search-content">
    {#if searchResultAssets.length > 0}
      <GalleryViewer
        enableAssetContextMenu
        assets={searchResultAssets}
        matchTimelineSize={embedded}
        scrollTop={embedded ? embeddedScrollTop : undefined}
        withStacked={true}
        {stackAssetIds}
        onViewerAction={handleViewerAction}
        assetInteraction={assetMultiSelectManager}
        onEndReached={loadNextPage}
        showArchiveIcon={true}
        {viewport}
        onReload={onSearchQueryUpdate}
        slidingWindowOffset={searchResultsElement.offsetTop}
      />
    {:else if !isLoading}
      <div class="flex min-h-[calc(66vh-11rem)] w-full place-content-center items-center dark:text-white">
        <div class="flex flex-col content-center items-center text-center">
          <Icon icon={mdiImageOffOutline} size="3.5em" />
          <p class="mt-5 text-3xl font-medium">{$t('no_results')}</p>
          <p class="text-base font-normal">{$t('no_results_description')}</p>
        </div>
      </div>
    {/if}

    {#if isLoading}
      <div class="flex items-center justify-center py-16">
        <LoadingSpinner size="giant" />
      </div>
    {/if}
  </section>

  <section>
    {#if assetMultiSelectManager.selectionActive}
      <div class="fixed inset-s-0 top-0 z-2 w-full">
        <AssetSelectControlBar>
          {const Actions = $derived(getAssetBulkActions($t, undefined, getSelectedSearchAssetIdsForAlbum))}
          <CommandPaletteDefaultProvider name={$t('assets')} actions={Object.values(Actions)} />

          <ActionButton action={Actions.CreateSharedLink} />
          <IconButton
            shape="round"
            color="secondary"
            variant="ghost"
            aria-label={$t('select_all')}
            icon={mdiSelectAll}
            onclick={handleSelectAll}
          />
          <ActionButton action={Actions.AddToAlbum} />
          {#if assetMultiSelectManager.isAllUserOwned}
            <FavoriteAction
              removeFavorite={assetMultiSelectManager.isAllFavorite}
              onFavorite={(ids, isFavorite) => {
                for (const id of ids) {
                  const asset = searchResultAssets.find((asset) => asset.id === id);
                  if (asset) {
                    asset.isFavorite = isFavorite;
                  }
                }
              }}
            />

            <ButtonContextMenu icon={mdiDotsVertical} title={$t('menu')}>
              <ActionMenuItem action={Actions.AddToAlbum} />
              <DownloadAction menuItem />
              <ChangeDate menuItem />
              <ChangeDescription menuItem />
              <ChangeLocation menuItem />
              <ActionMenuItem action={Actions.Archive} />
              <ActionMenuItem action={Actions.Unarchive} />
              <SetVisibilityAction menuItem onVisibilitySet={handleSetVisibility} />
              <ActionMenuItem action={Actions.Tag} />

              <DeleteAssets menuItem {onAssetDelete} onUndoDelete={onSearchQueryUpdate} />

              <hr />
              <ActionMenuItem action={Actions.RegenerateThumbnailJob} />
              <ActionMenuItem action={Actions.RefreshMetadataJob} />
              <ActionMenuItem action={Actions.TranscodeVideoJob} />
            </ButtonContextMenu>
          {:else}
            <DownloadAction />
          {/if}
        </AssetSelectControlBar>
      </div>
    {:else if !embedded}
      <div class="fixed inset-s-0 top-0 z-2 w-full">
        <ControlAppBar onClose={() => goto(previousRoute)} backIcon={mdiArrowLeft}>
          <div class="mx-auto w-full max-w-2xl pe-2">
            <SearchBar grayTheme={false} />
          </div>
          {#if searchResultAssets.length > 0 && !isLoading}
            <IconButton
              shape="round"
              color="secondary"
              variant="ghost"
              aria-label={$t('create_album_from_search_results')}
              title={$t('create_album_from_search_results')}
              icon={mdiPlusBoxOutline}
              onclick={openCreateAlbumFromSearch}
            />
          {/if}
        </ControlAppBar>
      </div>
    {/if}
  </section>
</section>
