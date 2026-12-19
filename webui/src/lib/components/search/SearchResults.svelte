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
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import type { TimelineAsset, Viewport } from '#lib/managers/timeline-manager/types.ts';
  import SearchResultAlbumModal from '#lib/modals/SearchResultAlbumModal.svelte';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import {
    albumMemberIds,
    albumSearch,
    collectionLoader,
    withTimelineVisibility,
    type AlbumSearchScope,
    type ExploreScope,
    type SearchTerms,
  } from '#lib/queries/collection.query.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import {
    UnifiedSearchError,
    cancelUnifiedSearch,
    fetchUnifiedSearch,
    semanticFeedback,
    unifiedTextQuery,
    type SpeechMatches,
    type UnifiedResponse,
  } from '#lib/queries/unified-search.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { lang, locale } from '#lib/stores/preferences.store.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { selectedDeviceLabel } from '#lib/utils/capture-devices.ts';
  import { parseUtcDate } from '#lib/utils/date-time.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { pageReturn } from '#lib/utils/page-return.ts';
  import { applyPhotoChanges, onPhotoChanges, ratingRemovals } from '#lib/utils/photo-refresh.svelte.ts';
  import { pixelSizeLabel } from '#lib/utils/pixel-sizes.ts';
  import { portraitLabels } from '#lib/utils/search-presets.ts';
  import { toTimelineAsset } from '#lib/utils/timeline-util.ts';
  import { circleLabel, type Circle } from '#lib/utils/travel-filter.ts';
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
    Button,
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
    mdiImageOutline,
    mdiPlusBoxOutline,
    mdiSelectAll,
  } from '@mdi/js';
  import { onDestroy, onMount, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteMap, SvelteSet } from 'svelte/reactivity';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import SpeechHit from './SpeechHit.svelte';

  /** 嵌入模式只展示照片；条件来自自有规则，不显示筛选标签或独立搜索工具栏。 */
  type Props = {
    scope?: AlbumSearchScope;
    collection?: {
      explore?: ExploreScope;
      latest?: boolean;
      albumIds?: string[];
      oldest?: boolean;
      shuffleSeed?: number;
      ratings?: (number | null)[];
    };
    square?: boolean;
    embedded?: boolean;
    searchTerms?: MetadataSearchDto | SmartSearchDto;
    onSetCover?: (id: string) => Promise<void>;
    onAssetClick?: (asset: AssetResponseDto) => void;
  };
  let { scope, collection, square = false, embedded = false, searchTerms, onAssetClick, onSetCover }: Props = $props();

  const query = createPreloadedQuery(getUserConfigQuery);
  const config = $derived(query.data);

  // 查看照片时父级会隐藏，保留网格尺寸，避免内容高度归零导致滚动位置丢失。
  const viewport: Viewport = $state({ width: 0, height: 0 });
  let searchResultsElement: HTMLElement | undefined = $state();

  const returnToSource = embedded ? undefined : pageReturn(() => Route.explore());

  let nextPage = $state(1);
  let pageSize = 0;
  let speech = $state<Record<string, SpeechMatches>>({});
  let speechTerms = $state<Parameters<typeof fetchUnifiedSearch>[0]>();
  let unifiedCursor: string | undefined;
  let semanticStatus = $state<UnifiedResponse['semanticStatus']>();
  let candidates = $state(false);
  let concepts = $state<string[]>([]);
  let unindexed = $state<string[]>([]);
  async function feedback(term: string, action: string) {
    await semanticFeedback(assetMultiSelectManager.assets[0].id, term, action);
    await onSearchQueryUpdate();
  }
  let semanticPhase = $state(false);
  let searchExpired = $state(false);
  let generation = 0;
  let searchAbort = new AbortController();
  let pollTimer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => {
    if (unifiedCursor) void cancelUnifiedSearch(unifiedCursor).catch(() => {});
    generation++;
    searchAbort.abort();
    if (pollTimer) clearTimeout(pollTimer);
  });
  let searchResultAlbums: AlbumResponseDto[] = $state([]);
  let searchResultAssets: AssetResponseDto[] = $state([]);
  let allSearchResultAssets: AssetResponseDto[] = $state([]);
  let stackAssetIds = $derived(new SvelteSet(allSearchResultAssets.map(({ id }) => id)));
  let isLoading = $state(true);
  let scrollTop = $state<number>();

  const pending = $derived(collection && !collection.albumIds && !collection.latest && !collection.explore);
  let loadCollection: ReturnType<typeof collectionLoader> | undefined;
  let total = $state<number>();
  let countFailed = $state(false);

  async function loadPendingCount() {
    if (!loadCollection || !pending) return;
    const requestGeneration = generation;
    countFailed = false;
    try {
      const count = await loadCollection.count(searchAbort.signal);
      if (requestGeneration === generation) total = count;
    } catch {
      if (requestGeneration === generation) countFailed = true;
    }
  }

  let collectionFailed = $state(false);
  let searchQuery = $derived(page.url.searchParams.get(QueryParameter.QUERY));
  let terms = $derived<SearchTerms>(searchTerms ?? (searchQuery ? JSON.parse(searchQuery) : {}));
  const portraitPlacement = $derived.by(() => {
    const filter = terms.filter as { forkPlacement?: { in?: string[] } } | undefined;
    const positions = filter?.forkPlacement?.in;
    if (Array.isArray(positions) && positions.length === 1 && typeof positions[0] === 'string') return positions[0];
  });
  const scoped = $derived(albumSearch(terms, scope));
  let members: Set<string> | undefined;
  let searchTermKeys = $derived(getObjectKeys(terms));

  $effect(() => {
    // 范围变化和临时条件变化都应重置分页。
    // eslint-disable-next-line @typescript-eslint/no-unused-expressions
    scoped;
    untrack(() => {
      candidates = false;
      concepts = [];
      unindexed = [];
      if (!embedded) {
        searchManager.setQuery(terms);
        searchResultsElement?.closest('.immich-scrollbar')?.scrollTo(0, 0);
      }
      if (!embedded && terms.filter && 'forkGeo' in terms.filter) void offlinePlaces.load();
      handlePromiseError(onSearchQueryUpdate());
    });
  });

  const onAssetDelete = (assetIds: string[]) => {
    assetMultiSelectManager.clear();
    removeSearchAssets(assetIds);
  };

  const removeSearchAssets = (assetIds: string[]) => {
    if (collection) {
      handlePromiseError(onSearchQueryUpdate());
      return;
    }
    const assetIdSet = new SvelteSet(assetIds);
    allSearchResultAssets = allSearchResultAssets.filter((asset) => !assetIdSet.has(asset.id));
    searchResultAssets = collapseStackedAssets(allSearchResultAssets);
  };

  // 版本数针对整组。分页和其他条件只决定命中项，不能把本人照片的版本条截断。
  const versionSearch = $derived.by(() => {
    const filter = terms.filter as
      | {
          forkVersionCount?: { gt: number };
          forkPhotoVersionsOverThree?: { eq: boolean };
          forkGroups?: { any?: { versionCount?: number; mediaCategory?: string }[] };
        }
      | undefined;
    return (
      filter?.forkVersionCount?.gt !== undefined ||
      filter?.forkPhotoVersionsOverThree?.eq === true ||
      !!filter?.forkGroups?.any?.some(
        (group) => group.versionCount !== undefined || group.mediaCategory === 'versions-over-three',
      )
    );
  });
  const fullVersionStack = (asset?: AssetResponseDto) =>
    versionSearch &&
    authManager.authenticated &&
    !authManager.isSharedLink &&
    asset?.ownerId === authManager.user.id &&
    asset?.type === 'IMAGE';

  const collapseStackedAssets = (assets: AssetResponseDto[]): AssetResponseDto[] => {
    const collapsed: AssetResponseDto[] = [];
    const stackIndexes = new SvelteMap<string, number>();
    const stackCounts = new SvelteMap<string, number>();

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
      if (fullVersionStack(asset)) return asset;
      const assetCount = stackId ? stackCounts.get(stackId) : undefined;
      return asset.stack && assetCount ? { ...asset, stack: { ...asset.stack, assetCount } } : asset;
    });
  };

  const handleArchive = (assetIds: string[], visibility: AssetVisibility) => {
    if (scope) return handlePromiseError(onSearchQueryUpdate());
    assetMultiSelectManager.clear();
    const expectedVisibility = terms.visibility ?? AssetVisibility.Timeline;
    if (visibility !== expectedVisibility && !terms.filter?.visibility?.in?.includes(visibility)) {
      onAssetDelete(assetIds);
      return;
    }

    const assetIdSet = new SvelteSet(assetIds);
    allSearchResultAssets = allSearchResultAssets.map((asset) =>
      assetIdSet.has(asset.id) ? { ...asset, visibility, isArchived: visibility === AssetVisibility.Archive } : asset,
    );
    searchResultAssets = collection ? [...allSearchResultAssets] : collapseStackedAssets(allSearchResultAssets);
  };

  const handleSetVisibility = (assetIds: string[]) => {
    assetMultiSelectManager.clear();
    onAssetDelete(assetIds);
  };

  const handleViewerAction = (action: Action) => {
    if ([AssetAction.ARCHIVE, AssetAction.DELETE, AssetAction.TRASH].includes(action.type)) {
      onAssetDelete([action.asset.id]);
    }
  };

  const handleSelectAll = () => {
    assetMultiSelectManager.selectAssets(searchResultAssets.map((asset) => toTimelineAsset(asset)));
  };

  const getSelectedSearchAssetIdsForAlbum = (): string[] => {
    const assetIds = new SvelteSet<string>();

    for (const selectedAsset of assetMultiSelectManager.assets) {
      const result = searchResultAssets.find(({ id }) => id === selectedAsset.id);
      if (!result) {
        continue;
      }

      const stackId = result.stack?.id;
      if (collection || !stackId) {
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
    const searchTerms = { ...scoped.terms };
    const smartSearch =
      Boolean(searchTerms.query?.trim() || searchTerms.queryAssetId) && config.machineLearning.clip.enabled;
    const assetIds: string[] = [];
    const seenAssetIds: Record<string, true> = Object.create(null);
    let pageNumber = 1;
    let albumCursor: string | undefined;
    const albumGeneration = generation;

    try {
      while (pageNumber > 0) {
        const searchDto: SearchTerms = { ...searchTerms, page: pageNumber, withExif: false };
        if (albumGeneration !== generation) throw new Error('Search changed');
        const unified = unifiedTextQuery(withTimelineVisibility({ ...searchDto, language: $lang }));
        const result = unified
          ? await fetchUnifiedSearch(unified, albumCursor, searchAbort.signal)
          : smartSearch
            ? await searchSmart({ smartSearchDto: withTimelineVisibility({ ...searchDto, language: $lang }) })
            : await searchAssets({ metadataSearchDto: withTimelineVisibility(searchDto) });
        const { assets } = result;
        if ('semanticStatus' in result) {
          if (result.semanticStatus === 'failed') throw new Error('Semantic search failed');
          albumCursor = assets.nextCursor ?? undefined;
          pageNumber = albumCursor ? 1 : 0;
          if (result.phase === 'semantic' && result.semanticStatus === 'pending') {
            await new Promise<void>((resolve) => setTimeout(resolve, 750));
          }
        } else pageNumber = Number(result.assets.nextPage) || 0;

        for (const asset of assets.items) {
          if ((members && !members.has(asset.id)) || seenAssetIds[asset.id]) {
            continue;
          }

          seenAssetIds[asset.id] = true;
          assetIds.push(asset.id);
        }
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

  onPhotoChanges((changes) => {
    applyPhotoChanges(allSearchResultAssets, changes);
    const required = terms.rating === undefined ? terms.filter?.rating?.eq : terms.rating;
    const removed =
      embedded &&
      !collection &&
      terms.forkAlbumBrowse &&
      ratingRemovals(changes, terms.forkAlbumBrowse.ratings, required);
    if (removed) {
      if (removed.length === 0) return;
      for (const id of removed) assetMultiSelectManager.removeAssetFromMultiselectGroup(id);
      removeSearchAssets(removed);
      // 页码分页的边界随移除前移，从首个不完整页补齐，已有 ID 在追加时去重。
      if (nextPage && pageSize) {
        if (isLoading) {
          generation++;
          searchAbort.abort();
          searchAbort = new AbortController();
          isLoading = false;
        }
        nextPage = Math.floor(allSearchResultAssets.length / pageSize) + 1;
        return loadNextPage();
      }
      return;
    }
    // 待整理还取决于已保存搜索的排除规则，需重新计算范围与总数。
    for (const { rating, isFavorite, dateChanged } of changes.values()) {
      if (dateChanged) return onSearchQueryUpdate();
      if (collection) {
        if (pending || (rating !== undefined && collection.ratings && !collection.ratings.includes(rating))) {
          return onSearchQueryUpdate();
        }
      } else if (
        (rating !== undefined &&
          (scope ||
            terms.forkAlbumBrowse?.ratings ||
            terms.rating !== undefined ||
            terms.filter?.rating !== undefined)) ||
        (isFavorite !== undefined &&
          (scope ||
            terms.forkAlbumBrowse?.favorites ||
            terms.isFavorite !== undefined ||
            terms.filter?.isFavorite !== undefined))
      ) {
        return onSearchQueryUpdate();
      }
    }
    if (!collection) searchResultAssets = collapseStackedAssets(allSearchResultAssets);
  });

  async function onSearchQueryUpdate() {
    if (unifiedCursor) void cancelUnifiedSearch(unifiedCursor).catch(() => {});
    members = undefined;
    generation++;
    searchAbort.abort();
    searchAbort = new AbortController();
    if (pollTimer) clearTimeout(pollTimer);
    pollTimer = undefined;
    unifiedCursor = undefined;
    semanticStatus = undefined;
    semanticPhase = false;
    searchExpired = false;
    assetMultiSelectManager.clear();
    nextPage = 1;
    pageSize = 0;
    speech = {};
    speechTerms = undefined;
    searchResultAssets = [];
    allSearchResultAssets = [];
    searchResultAlbums = [];
    total = undefined;
    countFailed = false;
    loadCollection = collection
      ? collectionLoader(
          collection.albumIds,
          $lang,
          config.machineLearning.clip.enabled,
          collection.ratings,
          collection.shuffleSeed,
          collection.latest,
          collection.oldest,
          collection.explore,
        )
      : undefined;
    await loadNextPage(true);
  }

  export const loadNextPage = async (force?: boolean, retrySemantic = false) => {
    if (!nextPage || (isLoading && !force)) {
      return;
    }
    if (pollTimer) clearTimeout(pollTimer);
    pollTimer = undefined;
    collectionFailed = false;
    const order = scoped.terms.forkAlbumBrowse?.order;
    isLoading = true;
    const requestGeneration = generation;

    const smartAlbum = embedded && !collection && !!scoped.terms.forkAlbumBrowse;
    const searchDto: SearchTerms = {
      page: nextPage,
      // 智能相簿先显示首屏，后续沿用同一页长，避免页码偏移导致跳项。
      ...(smartAlbum && { size: 24 }),
      withExif: true,
      ...scoped.terms,
    };

    try {
      if (scoped.membership && !members) {
        const ids = await albumMemberIds(
          scoped.membership,
          searchAbort.signal,
          $lang,
          config.machineLearning.clip.enabled,
        );
        if (requestGeneration !== generation) return;
        members = ids;
        if (ids.size === 0) {
          nextPage = 0;
          return;
        }
      }
      const request = withTimelineVisibility({ ...searchDto, language: $lang });
      const unified = unifiedTextQuery(request) ?? (order === 'random' && request.queryAssetId ? request : undefined);
      if (unified && order === 'random') {
        delete unified.page;
        unified.size = 60;
      } else if (unified && smartAlbum && searchDto.size) {
        unified.size = searchDto.size;
      }
      const result = loadCollection
        ? await loadCollection.page(nextPage, searchAbort.signal)
        : unified
          ? await fetchUnifiedSearch(unified, unifiedCursor, searchAbort.signal, retrySemantic, candidates)
          : Boolean(searchDto.query?.trim() || searchDto.queryAssetId) && config.machineLearning.clip.enabled
            ? await searchSmart(
                { smartSearchDto: withTimelineVisibility({ ...searchDto, language: $lang }) },
                { signal: searchAbort.signal },
              )
            : await searchAssets(
                { metadataSearchDto: withTimelineVisibility(searchDto) },
                { signal: searchAbort.signal },
              );
      if (requestGeneration !== generation) return;
      const { albums, assets } = result;
      if (collection && nextPage === 1 && 'total' in assets) {
        total = assets.total;
        if (total === undefined && pending) void loadPendingCount();
      }
      if (!scope) searchResultAlbums.push(...albums.items);
      const before = allSearchResultAssets.length;
      const seen = new SvelteSet(allSearchResultAssets.map(({ id }) => id));
      allSearchResultAssets.push(
        ...assets.items.filter(({ id }) => {
          if (seen.has(id) || (members && !members.has(id))) return false;
          seen.add(id);
          return true;
        }),
      );
      if (!collection?.explore && order && order !== 'random' && (unified || searchDto.queryAssetId)) {
        const direction = order === 'oldest' ? 1 : -1;
        allSearchResultAssets.sort((a, b) => direction * (Date.parse(a.fileCreatedAt) - Date.parse(b.fileCreatedAt)));
      }
      searchResultAssets = collection ? [...allSearchResultAssets] : collapseStackedAssets(allSearchResultAssets);
      if ('semanticStatus' in result) {
        Object.assign(speech, result.speech ?? {});
        speechTerms = unified;
        concepts = result.concepts ?? [];
        unindexed = result.unindexed ?? [];
        semanticStatus = result.semanticStatus;
        semanticPhase = result.phase === 'semantic';
        unifiedCursor = result.assets.nextCursor ?? undefined;
        nextPage = unifiedCursor ? 1 : 0;
        // 文字尚未翻完时不轮询；越过文字尾部后才等待后台结果，已显示照片不重排。
        if (result.phase === 'text' && assets.items.length < (unified?.size ?? 100) && unifiedCursor) {
          pollTimer = setTimeout(() => {
            pollTimer = undefined;
            handlePromiseError(loadNextPage());
          }, 0);
        } else if (
          (semanticPhase && semanticStatus === 'pending') ||
          (assets.items.length === 0 && unifiedCursor && semanticStatus !== 'failed')
        ) {
          pollTimer = setTimeout(() => {
            pollTimer = undefined;
            handlePromiseError(loadNextPage());
          }, 750);
        }
      } else {
        nextPage = 'nextPage' in assets ? Number(assets.nextPage) || 0 : 0;
        if (nextPage && assets.items.length > 0) pageSize = assets.items.length;
      }
      if (
        (members || collection?.explore) &&
        nextPage &&
        before === allSearchResultAssets.length &&
        !pollTimer &&
        semanticStatus !== 'failed'
      ) {
        pollTimer = setTimeout(() => handlePromiseError(loadNextPage()), 0);
      }
    } catch (error) {
      if (requestGeneration === generation && !searchAbort.signal.aborted) {
        if (collection || (order === 'random' && !(error instanceof UnifiedSearchError && error.status === 409)))
          collectionFailed = true;
        if (error instanceof UnifiedSearchError && error.status === 409) {
          searchExpired = true;
          nextPage = 0;
          if (pollTimer) clearTimeout(pollTimer);
          semanticStatus = undefined;
        } else handleError(error, $t('loading_search_results_failed'));
      }
    } finally {
      if (requestGeneration === generation) isLoading = false;
    }
  };

  // 大图连续翻片时，底层网格未必滚动到页尾。提前补下一页，关闭大图后沿用已加载的顺序。
  $effect(() => {
    if (!collection?.explore || !assetViewerManager.isViewing || !nextPage || isLoading || collectionFailed) return;
    const id = assetViewerManager.asset?.id;
    if (id && searchResultAssets.slice(-6).some((item) => item.id === id)) {
      untrack(() => handlePromiseError(loadNextPage()));
    }
  });

  function getHumanReadableDate(dateString: string) {
    if (dateString.includes('T') && !dateString.endsWith('T00:00:00.000Z') && !dateString.endsWith('T23:59:59.999Z'))
      return dateString.replace('T', ' ').replace(/\.\d+/, '');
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
      query: $t('search'),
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
      filter: $t('filter_by'),
    };
    return keyMap[key] || key;
  }

  function getExifFilterSummary(filter: Record<string, Record<string, number>>) {
    const labels: Record<string, string> = { iso: 'ISO', fNumber: '光圈', exposureTime: '快门', focalLength: '焦段' };
    const operators: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤', eq: '=' };
    return Object.entries(filter)
      .flatMap(([field, conditions]) => {
        if (field === 'forkGroups')
          return $t('rule_groups') + ' · ' + (conditions as unknown as { any: unknown[] }).any.length;
        if (field === 'forkGeo') {
          const circle = (conditions as unknown as { within: Circle }).within;
          const { title } = offlinePlaces.describe({ latitude: circle[0], longitude: circle[1] }, true);
          return title ? title + ' · ' + circle[2] + ' m' : $t('geo_circle') + ' · ' + circleLabel(circle);
        }
        if (field === 'takenAt')
          return Object.entries(conditions).map(
            ([op, v]) => $t('date') + ' ' + operators[op] + ' ' + getHumanReadableDate(String(v)),
          );
        if (field === 'forkShot' || field === 'forkPlacement')
          return portraitLabels(field, (conditions as unknown as { in: string[] }).in, $t);
        if (field === 'forkPixelSize')
          return $t('pixel_size') + ' · ' + pixelSizeLabel((conditions as unknown as { in: string[] }).in, $t);
        if (field === 'forkLightroomResult') return $t('lightroom_results');
        if (field === 'forkVersionCount')
          return $t('photo_versions_gt') + ' ' + (conditions as unknown as { gt: number }).gt;
        if (field === 'forkPhotoVersionsOverThree') return $t('photo_versions_over_three');
        if (field === 'forkAffinityResult') return $t('affinity_results');
        if (field === 'forkIphoneScreenshot') return $t('iphone_screenshots');
        if (field === 'forkIpadScreenshot') return $t('ipad_screenshots');
        return Object.entries(conditions).map(
          ([operator, value]) =>
            `${labels[field] ?? field} ${operators[operator] ?? operator} ${value}${field === 'focalLength' ? ' mm' : field === 'exposureTime' ? ' 秒' : ''}`,
        );
      })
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

    if (collection) {
      handlePromiseError(onSearchQueryUpdate());
      return;
    }
    if (terms.isNotInAlbum) {
      const assetIdSet = new SvelteSet(assetIds);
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
    const next = { ...terms };
    delete next[key];
    assetMultiSelectManager.clear();
    void goto(Route.search(next, scope?.key));
  }

  onMount(() => {
    // 独立搜索页和内嵌结果都使用各自的滚动容器。
    const scroller = searchResultsElement?.closest<HTMLElement>('.immich-scrollbar');
    if (!scroller) return;
    /** 同步内部容器的像素偏移，保持离屏照片和分页触发随用户滚动更新。 */
    const updateScroll = () => {
      scrollTop = scroller.scrollTop;
    };
    scroller.scrollTop = 0;
    updateScroll();
    scroller.addEventListener('scroll', updateScroll, { passive: true });
    return () => scroller.removeEventListener('scroll', updateScroll);
  });
</script>

<OnEvents {onAlbumAddAssets} {onAssetsArchive} {onAssetsUnarchive} />

{#if !embedded && searchTermKeys.length > 0}
  <section id="search-chips" class="mx-auto mt-24 w-full max-w-7xl px-4 sm:px-8 lg:px-12">
    {#if unindexed.length}<p class="mb-2 text-center text-sm">
        {$t('offlineSemantic.unknown')} · {unindexed.join(' · ')}
      </p>{/if}
    {#if concepts.length}
      <div class="mb-3 flex flex-wrap items-center justify-center gap-3 text-sm">
        <span>{candidates ? $t('offlineSemantic.candidate') : $t('offlineSemantic.rule')}</span>
        <button
          type="button"
          class="text-primary underline"
          onclick={() => {
            candidates = !candidates;
            handlePromiseError(onSearchQueryUpdate());
          }}>{$t(candidates ? 'offlineSemantic.back' : 'offlineSemantic.show')}</button
        >
      </div>
    {/if}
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
  bind:clientHeight={
    null,
    (height) => {
      if (height) viewport.height = height;
    }
  }
  bind:clientWidth={
    null,
    (width) => {
      if (width) viewport.width = width;
    }
  }
  bind:this={searchResultsElement}
>
  <section id="search-content">
    {#if collection && total !== undefined}<p class="mb-3 text-sm tabular-nums">
        {pending
          ? $t('pending_albums_description', { values: { count: total } })
          : $t('collection_count', { values: { count: total } })}
      </p>
    {:else if pending && searchResultAssets.length > 0}
      <p class="mb-3 text-sm text-gray-600 dark:text-gray-300" aria-live="polite">
        {#if countFailed}
          {$t('pending_count_error')}
          <button type="button" class="underline" onclick={loadPendingCount}>{$t('retry')}</button>
        {:else}
          {$t('pending_count_loading')}
        {/if}
      </p>
    {/if}
    {#if collectionFailed}<div role="alert" class="p-4">
        {$t('loading_search_results_failed')}
        <button type="button" class="underline" onclick={() => loadNextPage()}>{$t('retry')}</button>
      </div>{/if}
    {#if searchResultAssets.length > 0 || (embedded && collection && page.data.asset && searchResultsElement)}
      {#snippet overlay(asset: AssetResponseDto)}
        {#if !onAssetClick && !assetMultiSelectManager.selectionActive && speechTerms && speech[asset.id]?.cues.length}
          <SpeechHit {asset} terms={speechTerms} hit={speech[asset.id]} />
        {/if}
      {/snippet}
      <GalleryViewer
        {overlay}
        enableAssetContextMenu={!onAssetClick}
        {onAssetClick}
        {onSetCover}
        initialPlacement={portraitPlacement}
        assets={searchResultAssets}
        {square}
        matchTimelineSize={embedded}
        {scrollTop}
        withStacked={!collection}
        stackAssetIds={fullVersionStack(assetViewerManager.asset ?? undefined) ? undefined : stackAssetIds}
        onContextTrash={removeSearchAssets}
        onViewerAction={handleViewerAction}
        assetInteraction={assetMultiSelectManager}
        onEndReached={loadNextPage}
        showArchiveIcon={true}
        {viewport}
        onReload={onSearchQueryUpdate}
        slidingWindowOffset={searchResultsElement.offsetTop}
      />
    {:else if !isLoading && nextPage === 0 && !searchExpired}
      <div class="flex min-h-[calc(66vh-11rem)] w-full place-content-center items-center dark:text-white">
        <div class="flex flex-col content-center items-center text-center">
          <Icon icon={mdiImageOffOutline} size="3.5em" />
          <p class="mt-5 text-3xl font-medium">
            {pending && !collection?.ratings ? $t('pending_albums_empty') : $t('no_results')}
          </p>
          {#if !collection}<p class="text-base font-normal">{$t('no_results_description')}</p>{/if}
        </div>
      </div>
    {/if}

    {#if searchExpired}
      <div role="alert" class="flex items-center justify-center gap-2 p-4 text-sm">
        <span>{$t('search_expired')}</span>
        <button
          type="button"
          class="rounded-lg border px-3 py-2"
          onclick={() => handlePromiseError(onSearchQueryUpdate())}>{$t('search_restart')}</button
        >
      </div>
    {:else if semanticPhase && semanticStatus === 'failed'}
      <div role="alert" class="flex items-center justify-center gap-2 p-4 text-sm">
        <span>{$t('search_semantic_failed')}</span>
        <button
          type="button"
          class="rounded-lg border px-3 py-2"
          onclick={() => handlePromiseError(loadNextPage(true, true))}>{$t('retry')}</button
        >
      </div>
    {:else if semanticPhase && semanticStatus === 'pending'}
      <div role="status" class="flex items-center justify-center gap-2 p-4 text-sm">
        <LoadingSpinner size="small" /><span>{$t('search_semantic_pending')}</span>
      </div>
    {/if}
    {#if isLoading && !(semanticPhase && semanticStatus === 'pending')}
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

          {#if !embedded && concepts.length > 0 && assetMultiSelectManager.assets.length === 1 && assetMultiSelectManager.isAllUserOwned}
            <details class="relative">
              <summary class="cursor-pointer">{$t('offlineSemantic.node')}</summary>
              <div class="absolute inset-s-0 z-10 rounded-xl bg-white p-3 shadow-lg dark:bg-immich-dark-gray">
                {#each concepts as term, i (i)}
                  <div class="flex gap-3 whitespace-nowrap">
                    <strong>{term}</strong>
                    <button type="button" onclick={() => handlePromiseError(feedback(term, 'confirm'))}
                      >{$t('offlineSemantic.accept')}</button
                    >
                    <button type="button" onclick={() => handlePromiseError(feedback(term, 'exclude'))}
                      >{$t('offlineSemantic.exclude')}</button
                    >
                    <button type="button" onclick={() => handlePromiseError(feedback(term, 'reset'))}
                      >{$t('offlineSemantic.reset')}</button
                    >
                  </div>
                {/each}
              </div>
            </details>
          {/if}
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
          {#if onSetCover && assetMultiSelectManager.assets.length === 1}
            <Button
              shape="round"
              color="secondary"
              size="small"
              aria-label={$t('set_as_album_cover')}
              title={$t('set_as_album_cover')}
              leadingIcon={mdiImageOutline}
              onclick={() => {
                if (onSetCover)
                  handlePromiseError(
                    onSetCover(assetMultiSelectManager.assets[0].id).then(() => assetMultiSelectManager.clear()),
                  );
              }}><span class="hidden md:inline">{$t('set_as_album_cover')}</span></Button
            >
          {/if}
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
        <ControlAppBar onClose={returnToSource} backIcon={mdiArrowLeft}>
          <div class="mx-auto w-full max-w-2xl pe-2">
            <SearchBar grayTheme={false} {scope} onRemoveScope={() => handlePromiseError(searchManager.submit())} />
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
