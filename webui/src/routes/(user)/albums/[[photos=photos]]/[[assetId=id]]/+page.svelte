<script lang="ts">
  import { scrollMemory } from '#lib/actions/scroll-memory.svelte.ts';
  import AlbumCategories from '#lib/components/album-page/AlbumCategories.svelte';
  import AlbumPhotoLayout from '#lib/components/album-page/AlbumPhotoLayout.svelte';
  import AlbumViewToggle from '#lib/components/album-page/AlbumViewToggle.svelte';
  import Albums from '#lib/components/album-page/AlbumsList.svelte';
  import RatingFilter, { selectedRatings } from '#lib/components/album-page/RatingFilter.svelte';
  import { albumPhotoLayout } from '#lib/components/album-page/album-browse.svelte.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import EmptyPlaceholder from '#lib/components/shared-components/EmptyPlaceholder.svelte';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import { savedSearchSidebarManager as tree } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
  import AlbumCategoryModal from '#lib/modals/AlbumCategoryModal.svelte';
  import AlbumHeadingModal from '#lib/modals/AlbumHeadingModal.svelte';
  import AlbumOrganizationModal from '#lib/modals/AlbumOrganizationModal.svelte';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { getAlbumMediaQuery } from '#lib/queries/album-sort.query.ts';
  import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    getSearchCatalogQuery,
    moveSmartAlbumsMutation,
    resolveAlbumFolder,
    searchFolderMoveMutation,
  } from '#lib/queries/search-preset.query.ts';
  import { smartVisibility } from '#lib/queries/smart-visibility.query.ts';
  import { Route } from '#lib/route.ts';
  import { ensureAlbumGroup, manageAlbumGroup, showGroupMenu } from '#lib/services/album-group.service.ts';
  import { handleUpdateAlbumsCustomGroup, isAlbumEditor, isAlbumOwner } from '#lib/services/album.service.ts';
  import { AlbumFilter, AlbumGroupBy, albumViewSettings, locale } from '#lib/stores/preferences.store.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import {
    albumMatcher,
    categoryFor,
    directoryGroups,
    groupLabel,
    sharedDirectory,
    smartEntries,
  } from '#lib/utils/album-directory.ts';
  import { albumScope } from '#lib/utils/album-navigation.ts';
  import { createAlbumAndRedirect, findFilterOption } from '#lib/utils/album-utils.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { photoOrder } from '#lib/utils/photo-order.svelte.ts';
  import { AssetTypeEnum } from '@immich/sdk';
  import { Button, IconButton, modalManager } from '@immich/ui';
  import { mdiArrowDown, mdiArrowUp, mdiPlus } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { debounce, noop } from 'lodash-es';
  import { onDestroy, onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteMap } from 'svelte/reactivity';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import AlbumsControls from '../../AlbumsControls.svelte';
  import type { PageData } from './$types';

  onDestroy(() => {
    tree.search = '';
  });

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  // 路由只负责认证。相册请求中断时保留上次结果和智能相册，允许在原地重试。
  const queries = {
    ownedAlbums: createQuery(
      () => ({ ...getAllAlbumsQuery({ isOwned: true }), staleTime: 0 }),
      () => queryClient,
    ),
    sharedAlbums: createQuery(
      () => ({ ...getAllAlbumsQuery({ isShared: true }), staleTime: 0 }),
      () => queryClient,
    ),
  };

  const smartCatalog = createQuery(getSearchCatalogQuery, () => queryClient);
  const mirrors = $derived(new Set(smartCatalog.data?.presets.map((p) => p.sharedAlbumId)));
  const ownedAlbums = $derived((queries.ownedAlbums.data ?? []).filter((a) => !mirrors.has(a.id)));
  const preferences = $derived(browsePreferences('albums'));
  const layout = albumPhotoLayout();
  const sorting = $derived(photoOrder(preferences));
  let flat = $derived(preferences.read('flat') === 'true');
  let ratings = $derived(preferences.ratings());
  const directory = createQuery(getAlbumCategoriesQuery, () => queryClient);
  const visibility = smartVisibility();
  const smartAlbums = $derived(smartEntries(smartCatalog.data));
  const shared = $derived(sharedDirectory(queries.sharedAlbums.data ?? [], smartAlbums));
  const sharedAlbums = $derived(shared.regular);
  // 绑定仍可能存在于已取消共享的智能相簿，标记只取当前共享目录。
  const sharedById = $derived(new Map(queries.sharedAlbums.data?.map((album) => [album.id, album])));
  const sharedIds = $derived(new Set([...sharedAlbums, ...shared.smart].map(({ id }) => id)));
  const allAlbums = $derived([
    ...new Map([...ownedAlbums, ...sharedAlbums].map((album) => [album.id, album])).values(),
  ]);
  // 首次加载时并行请求两份目录，避免只渲染规则并抢先为每张智能卡片请求封面。
  const loadingDirectory = $derived(
    visibility.isPending || directory.isPending || queries.ownedAlbums.isPending || smartCatalog.isPending,
  );
  const folders = $derived(smartCatalog.data?.folders ?? []);
  const groupNames = $derived(
    [
      ...new Set([
        ...[...allAlbums, ...smartAlbums].map((album) => album.customGroupName?.trim() || ''),
        ...folders.map((f) => f.name.trim()),
      ]),
    ].sort(),
  );
  const requestedFolderId = $derived((page.shallow?.url ?? page.url).searchParams.get('folderId'));
  const linkedFolder = $derived(folders.find((f) => f.id === requestedFolderId));
  let groupName = $derived<string | null>(
    requestedFolderId === 'ungrouped'
      ? ''
      : (linkedFolder?.name.trim() ?? (page.shallow?.url ?? page.url).searchParams.get('group')),
  );
  // 旧链接可能只有分组或文件夹，按目录归属打开。普通入口始终进入默认大组。
  let categoryId = $derived.by(() => {
    const params = (page.shallow?.url ?? page.url).searchParams;
    const category = params.get('category');
    if (category === 'default') return '';
    if (category) return category;
    const group = requestedFolderId === 'ungrouped' ? '' : (linkedFolder?.name ?? params.get('group'));
    return group === null ? '' : categoryFor(directory.data, group);
  });
  const folder = $derived(folders.find((f) => f.name.trim() === groupName));
  const categoryName = $derived(
    directory.data?.categories.find((category) => category.id === categoryId)?.name ?? $t('album_category_default'),
  );
  // 左栏数量跟随所有权和大组，文字搜索不隐藏导航，方便在搜索中继续切换分组。
  const categoryAlbums = $derived(
    [...allAlbums, ...smartAlbums].filter((album) => {
      if ('preset' in album && visibility.data?.[album.preset.id] === 'true') return false;
      const filter = findFilterOption($albumViewSettings.filter);
      if (filter === AlbumFilter.Owned && !('preset' in album) && !isAlbumOwner(album)) return false;
      if (filter === AlbumFilter.Shared && !sharedIds.has(album.id)) return false;
      const parent = categoryFor(directory.data, album.customGroupName);
      return parent === categoryId;
    }),
  );
  let media = $state<AssetTypeEnum>();
  const mediaOptions = $derived(getAlbumMediaQuery(categoryAlbums, true));
  const filterEnabled = $derived(!!media && !loadingDirectory && mediaOptions.enabled);
  const counts = createQuery(
    () => ({ ...mediaOptions, enabled: filterEnabled }),
    () => queryClient,
  );
  // 进入大分区后提前准备媒体标记，连续切换分区时取消尚未开始的预取。
  $effect(() => {
    if (media || !categoryId || loadingDirectory || categoryAlbums.length < 16) return;
    const options = mediaOptions;
    const timer = setTimeout(() => void queryClient.prefetchQuery(options), 500);
    return () => clearTimeout(timer);
  });
  function matchesMedia(id: string) {
    const types = counts.data?.values.get(id);
    return media === AssetTypeEnum.Video ? types?.video : types?.image;
  }
  onMount(() => {
    const refresh = debounce(
      () => {
        for (const key of [
          'album-media',
          'saved-search-cover',
          'smart-album-count',
          'album-sort-value',
          'album-sort',
        ]) {
          void queryClient.invalidateQueries({ queryKey: [key] });
        }
      },
      750,
      { maxWait: 5000 },
    );
    const cleanup = [
      eventManager.on({
        AlbumAddAssets: refresh,
        AlbumRemoveAssets: refresh,
        AssetsTag: refresh,
        AssetsArchive: refresh,
        AssetsUnarchive: refresh,
        AssetsDelete: refresh,
        PhotosChanged: refresh,
      }),
      websocketEvents.on('on_upload_success', refresh),
      websocketEvents.on('on_asset_trash', refresh),
      websocketEvents.on('on_asset_delete', refresh),
      websocketEvents.on('on_asset_update', refresh),
    ];
    return () => {
      refresh.cancel();
      for (const off of cleanup) off();
    };
  });
  const checking = $derived(media && categoryAlbums.length > 0 && counts.isPending);
  const mediaFailed = $derived(media && (counts.isError || counts.data?.failed));
  // 全部与照片可能命中完全相同的目录，复用原数组以免触发下游分组和排序。
  const mediaAlbums = $derived.by(() => {
    if (!media || checking) return categoryAlbums;
    const result = categoryAlbums.filter((album) => matchesMedia(album.id));
    return result.length === categoryAlbums.length ? categoryAlbums : result;
  });
  const match = $derived(albumMatcher(tree.search, directory.data, $t('ungrouped'), $t('album_category_default')));
  const matchedAlbums = $derived(mediaAlbums.filter((album) => match(album)));
  const navigationGroups = $derived(
    directoryGroups(
      matchedAlbums,
      folders.filter((item) => categoryFor(directory.data, item.name) === categoryId),
      $locale,
      !media && !tree.search.trim() && $albumViewSettings.filter !== AlbumFilter.Shared,
    ),
  );
  const sortableGroups = $derived(navigationGroups.filter((group) => group.name));
  const folderIndex = $derived(sortableGroups.findIndex((group) => group.name === groupName));
  let sortingFolder = $state(false);
  const groupDragType = 'application/x-unimich-album-group';
  let draggingGroup = $state('');
  let insertion = $state<{ name: string; after: boolean }>();

  function startGroupDrag(event: DragEvent, name: string) {
    if (!name || sortingFolder || !event.dataTransfer) return;
    draggingGroup = name;
    event.dataTransfer.setData(groupDragType, name);
    event.dataTransfer.effectAllowed = 'move';
  }

  function endGroupDrag() {
    draggingGroup = '';
    insertion = undefined;
  }

  function hoverGroup(event: DragEvent & { currentTarget: HTMLButtonElement }, name: string) {
    if (!draggingGroup || !name || !event.dataTransfer?.types.includes(groupDragType)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'move';
    const rect = event.currentTarget.getBoundingClientRect();
    const after =
      event.currentTarget.dataset.groupTitle !== undefined || matchMedia('(min-width: 48rem)').matches
        ? event.clientY > rect.top + rect.height / 2
        : event.clientX > rect.left + rect.width / 2;
    insertion = name === draggingGroup ? undefined : { name, after };
  }

  function dropGroup(event: DragEvent, name: string) {
    if (!draggingGroup || event.dataTransfer?.getData(groupDragType) !== draggingGroup) return;
    event.preventDefault();
    const source = draggingGroup;
    const target = insertion;
    endGroupDrag();
    if (target?.name === name) void moveGroup(source, name, target.after);
  }

  function moveFolder(down: boolean) {
    const target = sortableGroups[folderIndex + (down ? 1 : -1)];
    if (groupName && target) void moveGroup(groupName, target.name, down);
  }

  async function moveGroup(source: string, target: string, after: boolean) {
    if (sortingFolder || !smartCatalog.data || smartCatalog.isError || directory.isError) return;
    const from = sortableGroups.findIndex((group) => group.name === source);
    const to = sortableGroups.findIndex((group) => group.name === target);
    const slot = to + Number(after);
    if (from === -1 || to === -1 || slot === from || slot === from + 1) return;
    sortingFolder = true;
    try {
      // 旧普通分组可能只有相册上的名称，确认移动时才补齐个人目录。
      const legacyTarget = sortableGroups[to].regularOnly;
      const next = sortableGroups.slice(to + 1).find((item) => !item.regularOnly && item.name !== source);
      const id = await resolveAlbumFolder(source);
      if (!id) return;
      const anchor = await resolveAlbumFolder(target);
      if (!anchor) return;
      // 新建目录可能排到末尾，先让落点回到原有相邻目录之前。
      if (legacyTarget && next) {
        const remaining = folders.filter((item) => item.id !== id);
        if (remaining[remaining.findIndex((item) => item.id === anchor) + 1]?.id !== next.id) {
          await executeMutation(searchFolderMoveMutation, [{ id: anchor, beforeId: next.id }]);
        }
      }
      // 接口按全局目录顺序插入，不能把分区末尾直接当作全局末尾。
      const siblings = folders.filter((item) => item.id !== id);
      const index = siblings.findIndex((item) => item.id === anchor);
      if (index === -1) return;
      const beforeId = after ? (siblings[index + 1]?.id ?? null) : anchor;
      await executeMutation(searchFolderMoveMutation, [{ id, beforeId }]);
    } finally {
      sortingFolder = false;
    }
  }

  async function createGroup() {
    const result = await manageAlbumGroup($t, { action: 'create', category: categoryId });
    if (!result) return;
    tree.search = '';
    categoryId = result.category;
    selectGroup(result.group);
  }
  function selectCategory(id: string) {
    categoryId = id;
    selectGroup(null);
  }

  function selectGroup(name: string | null) {
    groupName = name;
    const folderId = folders.find((item) => item.name.trim() === name)?.id;
    void goto(albumScope(categoryId, name, folderId), { replace: true, shallow: true });
  }

  // 拖动仅接受本页卡片，排序仍由卡片容器处理。分组名为空表示移到未分组。
  const albumDragType = 'application/x-unimich-group-album';
  let draggedId: string | undefined;
  let highlighted: HTMLElement | undefined;
  function highlight(target?: HTMLElement) {
    if (highlighted === target) return;
    highlighted?.removeAttribute('data-album-hover');
    highlighted = target;
    highlighted?.setAttribute('data-album-hover', '');
  }
  let movingAlbum = false;

  function startAlbumDrag(event: DragEvent) {
    if (movingAlbum || !event.dataTransfer || !(event.target instanceof Element)) return;
    draggedId = event.target.closest<HTMLElement>('[data-group-album-id]')?.dataset.groupAlbumId;
    if (!draggedId) return;
    event.dataTransfer.setData(albumDragType, draggedId);
    event.dataTransfer.effectAllowed = 'move';
  }

  function endAlbumDrag() {
    draggedId = undefined;
    highlight();
  }

  // 侧栏位于页面容器外，统一校验本页拖动及目标，保留侧栏原有的文件夹排序。
  function acceptAlbum(event: DragEvent) {
    if (!draggedId || movingAlbum || selectionMode || !event.dataTransfer?.types.includes(albumDragType)) return;
    const target =
      event.target instanceof Element
        ? event.target.closest<HTMLElement>('[data-album-group], [data-album-category]')
        : null;
    if (!target || !directory.data || directory.isError) return;
    const { albumGroup: group, albumCategory: category } = target.dataset;
    const album = categoryAlbums.find((item) => item.id === draggedId);
    if (!album || (!('preset' in album) && !isAlbumEditor(album))) return;
    if (group !== undefined) {
      if (!groupNames.includes(group) || (album.customGroupName?.trim() || '') === group) return;
    } else if (
      category === undefined ||
      category === categoryId ||
      !smartCatalog.isSuccess ||
      !queries.sharedAlbums.isSuccess ||
      !queries.ownedAlbums.isSuccess ||
      (category && directory.data.categories.every((item) => item.id !== category))
    )
      return;
    event.preventDefault();
    event.stopPropagation();
    event.dataTransfer.dropEffect = 'move';
    return { target, album, group, category };
  }

  async function dropAlbum(event: DragEvent) {
    const accepted = acceptAlbum(event);
    endAlbumDrag();
    if (!accepted || event.dataTransfer?.getData(albumDragType) !== accepted.album.id || !directory.data) return;
    const { album, group, category } = accepted;
    movingAlbum = true;
    try {
      let name = group;
      if (category !== undefined) {
        // 与添加照片时的新建相册一致，按分区解析未分组，保留源组及其他成员。
        name =
          categoryFor(directory.data, '') === category
            ? ''
            : await ensureAlbumGroup(directory.data, groupNames, category, $t('ungrouped'));
      }
      if (name === undefined) return;
      if ('preset' in album) {
        const folderId = await resolveAlbumFolder(name);
        if (folderId !== undefined)
          await executeMutation(moveSmartAlbumsMutation, [{ presets: [album.preset], folderId }]);
      } else {
        await handleUpdateAlbumsCustomGroup([album.id], name || null);
      }
    } finally {
      movingAlbum = false;
    }
  }

  function groupMenu(event: MouseEvent, name: string) {
    const active = groupName === name;
    showGroupMenu(event, $t, name, (result) => {
      if (!active) return;
      categoryId = result.category;
      selectGroup(result.group);
    });
  }

  // 删除/移动分组或切换所有权后清除已失效的左栏选择，保留跨范围的相簿勾选。
  $effect(() => {
    if (
      directory.data &&
      queries.sharedAlbums.data &&
      queries.ownedAlbums.data &&
      smartCatalog.data &&
      !folder &&
      groupName !== null &&
      categoryAlbums.every((album) => (album.customGroupName?.trim() || '') !== groupName)
    )
      groupName = null;
  });
  // 删除当前大组后回默认，避免继续使用已经不存在的父节点而显示空白。
  $effect(() => {
    if (categoryId && directory.data && directory.data.categories.every((category) => category.id !== categoryId))
      selectCategory('');
  });

  const searchQuery = $derived(tree.search);

  // 绑定值直接驱动筛选，避免oninput先于bind更新时读取上一字符。
  const onSearch = noop;
  const onReset = () => {
    tree.search = '';
  };
  // 分组由左栏统一导航；仅在本页平铺结果，不改写已有偏好或其他页面的折叠状态。
  const workspaceSettings = $derived({ ...$albumViewSettings, groupBy: AlbumGroupBy.None });
  let selectableAlbumIds: string[] = $state([]);
  let selectedAlbumIds: string[] = $state([]);
  let selectionMode = $state(false);
  const hasRegular = $derived(
    mediaAlbums.some(
      (a) => !('preset' in a) && (groupName === null || (a.customGroupName?.trim() || '') === groupName),
    ),
  );
  const selectedPresets = $derived(smartAlbums.filter((a) => selectedAlbumIds.includes(a.id)).map((a) => a.preset));
  const visibleSmart = $derived(
    mediaAlbums.filter((a) => 'preset' in a).filter((a) => groupName === null || groupName === a.customGroupName),
  );
  let selectedAlbums = $derived(
    [...new Map([...ownedAlbums, ...sharedAlbums].map((album) => [album.id, album])).values()].filter((album) =>
      selectedAlbumIds.includes(album.id),
    ),
  );

  // 整段改名包含搜索和共享筛选暂时隐藏的同组相簿。批量设置只处理明确选中的相簿。
  // 目录使用原分组名作键，同名小标题不能跨组编辑。
  const keysByGroup = $derived.by(() => {
    const keys = new SvelteMap<string, Set<string>>();
    for (const album of [...allAlbums, ...smartAlbums]) {
      const name = album.customGroupName?.trim();
      if (!name) continue;
      if (!keys.has(name)) keys.set(name, new Set());
      keys.get(name)?.add(album.id);
    }
    return keys;
  });
  const headingKeys = $derived(keysByGroup.get(groupName ?? '') ?? new Set<string>());
  const canSetHeading = $derived(
    !!groupName &&
      !!directory.data &&
      !directory.isError &&
      selectedAlbumIds.length > 0 &&
      selectedAlbumIds.every((id) => headingKeys.has(id)),
  );
  async function editHeading(section?: string, name = groupName) {
    const keysInGroup = name && keysByGroup.get(name);
    if (!name || !keysInGroup || !directory.data || directory.isError) return;
    const headings = directory.data.headings ?? {};
    const keys = section ? [...keysInGroup].filter((id) => headings[id] === section) : [...selectedAlbumIds];
    if (keys.length === 0 || keys.some((key) => !keysInGroup.has(key))) return;
    const choices = [...new Set([...keysInGroup].map((key) => headings[key]).filter(Boolean))];
    const saved = await modalManager.show(AlbumHeadingModal, {
      groupName: name,
      label: groupLabel(directory.data, name),
      keys,
      headings,
      choices,
      editing: !!section,
    });
    if (saved && !section) selectedAlbumIds = [];
  }

  const toggleAlbumSelection = (albumId: string) => {
    selectedAlbumIds = selectedAlbumIds.includes(albumId)
      ? selectedAlbumIds.filter((id) => id !== albumId)
      : [...selectedAlbumIds, albumId];
  };

  const selectAllAlbums = () => {
    const allSelected = selectableAlbumIds.every((id) => selectedAlbumIds.includes(id));
    selectedAlbumIds = allSelected
      ? selectedAlbumIds.filter((id) => !selectableAlbumIds.includes(id))
      : [...new Set([...selectedAlbumIds, ...selectableAlbumIds])];
  };

  const setSelectionMode = (enabled: boolean) => {
    selectionMode = enabled;
    if (!enabled) {
      selectedAlbumIds = [];
    }
  };
</script>

<svelte:window
  ondragover={(event) => highlight(acceptAlbum(event)?.target)}
  ondragleave={(event) => {
    if (!event.relatedTarget) highlight();
  }}
  ondrop={dropAlbum}
/>

<UserPageLayout title={data.meta.title} truncateTitle {@attach scrollMemory({ routeStartsWith: Route.albums() })}>
  {#snippet buttons()}
    {#if flat && hasRegular && !selectionMode}
      <RatingFilter {ratings} onchange={(next) => (ratings = preferences.saveRatings(next))} />
    {/if}
  {/snippet}
  <div
    role="group"
    aria-label={$t('albums')}
    ondragstart={startAlbumDrag}
    ondragend={endAlbumDrag}
    class="min-w-0 rounded-xl border border-gray-200 dark:border-immich-dark-gray"
  >
    <AlbumCategories {categoryId} categories={directory.data?.categories} {selectCategory}>
      {#if directory.isError}
        <Button size="small" variant="ghost" onclick={() => directory.refetch()}>{$t('album_categories_retry')}</Button>
      {:else}
        <Button
          size="small"
          variant="ghost"
          disabled={!directory.data}
          onclick={() => modalManager.show(AlbumCategoryModal, { groupNames })}>{$t('album_categories_manage')}</Button
        >
      {/if}
      <Button
        size="small"
        variant="ghost"
        disabled={loadingDirectory || !directory.data || !smartCatalog.isSuccess || !queries.ownedAlbums.isSuccess}
        onclick={() =>
          directory.data &&
          modalManager.show(AlbumOrganizationModal, {
            albums: [...allAlbums, ...smartAlbums],
            directory: directory.data,
            groupNames,
            initialGroup: groupName,
          })}>{$t('album_organization')}</Button
      >
      <div
        role="group"
        aria-label={$t('media_type')}
        class="ms-auto flex items-center gap-0.5 rounded-full bg-gray-100 p-1 dark:bg-gray-800"
      >
        {#each [{ value: undefined, label: $t('all') }, { value: AssetTypeEnum.Image, label: $t('photos') }, { value: AssetTypeEnum.Video, label: $t('videos') }] as option (option.label)}
          <button
            type="button"
            class="h-8 rounded-full px-3 text-sm font-medium hover:bg-immich-primary/10 aria-pressed:bg-immich-primary aria-pressed:text-white dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg"
            aria-pressed={media === option.value}
            onclick={() => {
              if (media !== option.value) {
                if (selectedAlbumIds.length > 0) selectedAlbumIds = [];
                media = option.value;
              }
            }}>{option.label}</button
          >
        {/each}
      </div>
    </AlbumCategories>
    {#if mediaFailed}
      <div role="alert" class="flex items-center justify-center gap-2 p-2">
        {$t('album_media_failed')}<Button size="small" onclick={() => counts.refetch()}>{$t('retry')}</Button>
      </div>
    {/if}

    <div
      role="group"
      aria-label={$t('album_management_toolbar')}
      class="flex flex-wrap items-center gap-2 border-b p-3"
    >
      <AlbumsControls
        flat={flat && hasRegular && !selectionMode}
        {sorting}
        {categoryId}
        onCustomSort={() => (flat = false)}
        {selectableAlbumIds}
        {selectedAlbumIds}
        {selectedAlbums}
        {selectedPresets}
        {groupNames}
        {selectionMode}
        bind:searchQuery={tree.search}
        {onSearch}
        {onReset}
        onSelectAll={selectAllAlbums}
        onSetSelectionMode={setSelectionMode}
        onSetHeading={canSetHeading ? () => editHeading() : undefined}
        onClearSelection={() => (selectedAlbumIds = [])}
      />
      {#if flat && hasRegular && !selectionMode}<AlbumPhotoLayout {layout} />{/if}
      {#if !selectionMode && smartCatalog.data}
        <Button
          size="small"
          variant="ghost"
          onclick={() => modalManager.show(SavedSearchEditor, { folders, groupNames, groupName })}
          >{$t('saved_searches_new')}</Button
        >
      {/if}
      {#if folderIndex >= 0}
        <div class="flex shrink-0 items-center gap-1">
          <Button
            size="small"
            variant="ghost"
            leadingIcon={mdiArrowUp}
            aria-label={$t('saved_searches_folder_up')}
            title={$t('saved_searches_folder_up')}
            disabled={sortingFolder || folderIndex <= 0}
            onclick={() => moveFolder(false)}
            ><span class="hidden md:inline">{$t('saved_searches_folder_up')}</span></Button
          >
          <Button
            size="small"
            variant="ghost"
            leadingIcon={mdiArrowDown}
            aria-label={$t('saved_searches_folder_down')}
            title={$t('saved_searches_folder_down')}
            disabled={sortingFolder || folderIndex >= sortableGroups.length - 1}
            onclick={() => moveFolder(true)}
            ><span class="hidden md:inline">{$t('saved_searches_folder_down')}</span></Button
          >
        </div>
      {/if}
      <AlbumViewToggle />
    </div>

    <div class="grid min-w-0 md:grid-cols-[180px_minmax(0,1fr)]">
      <nav
        aria-label={$t('album_group_navigation')}
        class="flex gap-1 overflow-x-auto border-b bg-gray-50 p-2 md:block md:overflow-visible md:border-e md:border-b-0 dark:bg-immich-dark-gray/20"
      >
        <div class="flex shrink-0 items-center justify-between md:ps-3">
          <h2 class="hidden text-sm font-semibold text-immich-fg/70 md:block dark:text-immich-dark-fg/70">
            {$t('group_custom')}
          </h2>
          {#if !loadingDirectory}<IconButton
              icon={mdiPlus}
              variant="ghost"
              shape="round"
              aria-label={$t('album_group_new')}
              title={$t('album_group_new')}
              disabled={!directory.data || !smartCatalog.data}
              onclick={createGroup}
            />{/if}
        </div>
        {#if loadingDirectory}<p role="status" class="px-3 py-2 text-sm">{$t('loading')}</p>{:else}<button
            type="button"
            class="mb-1 flex shrink-0 items-center gap-2 rounded-lg px-3 py-2 text-start text-sm hover:bg-gray-100 md:w-full dark:hover:bg-immich-dark-gray {groupName ===
            null
              ? 'bg-immich-primary/10'
              : ''}"
            aria-pressed={groupName === null}
            onclick={() => selectGroup(null)}
          >
            <span class="grow whitespace-nowrap md:whitespace-normal">{$t('album_all_groups')}</span><span
              class="text-immich-fg/70 tabular-nums dark:text-immich-dark-fg/70">{matchedAlbums.length}</span
            >
          </button>
          {#each navigationGroups as group (group.name)}
            <button
              type="button"
              class="mb-1 flex shrink-0 items-center gap-2 rounded-lg px-3 py-2 text-start text-sm hover:bg-gray-100 md:w-full dark:hover:bg-immich-dark-gray {groupName ===
              group.name
                ? 'bg-immich-primary/10'
                : ''}"
              aria-pressed={groupName === group.name}
              data-album-group={group.name}
              draggable={!!group.name &&
                !sortingFolder &&
                !!smartCatalog.data &&
                !smartCatalog.isError &&
                !directory.isError}
              title={group.name ? $t('saved_searches_drag_folder') : undefined}
              class:opacity-40={!!group.name && draggingGroup === group.name}
              class:cursor-grab={!!group.name}
              data-insert={insertion?.name === group.name ? (insertion.after ? 'after' : 'before') : undefined}
              ondragstart={(event) => startGroupDrag(event, group.name)}
              ondragover={(event) => hoverGroup(event, group.name)}
              ondragleave={(event) => {
                if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)))
                  insertion = undefined;
              }}
              ondrop={(event) => dropGroup(event, group.name)}
              ondragend={endGroupDrag}
              onclick={() => selectGroup(group.name)}
              oncontextmenu={(event) => groupMenu(event, group.name)}
            >
              <span class="grow whitespace-nowrap md:break-all md:whitespace-normal"
                >{groupLabel(directory.data, group.name) || $t('ungrouped')}</span
              ><span class="text-immich-fg/70 tabular-nums dark:text-immich-dark-fg/70">{group.count}</span>
            </button>
          {/each}
        {/if}
      </nav>
      <div class="min-w-0 p-3 md:p-4">
        <p class="mb-2 text-sm text-immich-fg/70 dark:text-immich-dark-fg/70">
          {categoryName}{groupName === null ? '' : ` / ${groupLabel(directory.data, groupName) || $t('ungrouped')}`}
        </p>
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 class="text-lg font-semibold">
            {groupName === null ? categoryName : groupLabel(directory.data, groupName) || $t('ungrouped')}
          </h2>
          {#if !loadingDirectory && !selectionMode && hasRegular}
            <div class="section-tabs">
              {#each [false, true] as mode (mode)}
                <button
                  type="button"
                  class="section-tab"
                  aria-pressed={flat === mode}
                  onclick={() => {
                    flat = mode;
                    preferences.save('flat', String(mode));
                  }}
                  >{mode
                    ? $t(visibleSmart.length > 0 ? 'album_flat_regular' : 'album_flat_view')
                    : $t('albums')}</button
                >
              {/each}
            </div>
          {/if}
        </div>
        {#if queries.ownedAlbums.isError || queries.sharedAlbums.isError}
          <div role="alert" class="flex items-center gap-2 py-3 text-sm">
            {$t('error_loading_albums')}
            <Button size="small" onclick={() => queries.ownedAlbums.refetch()}>{$t('retry')}</Button>
          </div>
        {/if}
        {#if loadingDirectory}
          <p role="status" class="p-4 text-sm">{$t('loading')}</p>
        {:else if requestedFolderId && requestedFolderId !== 'ungrouped' && !linkedFolder}
          {#if smartCatalog.data}<p class="p-4">{$t('saved_searches_folder_missing')}</p>
            <Button href={Route.albums()}>{$t('albums')}</Button>{/if}
        {:else if !media && folder && visibleSmart.length === 0 && !hasRegular}<p class="p-4">
            {$t('saved_searches_empty_folder')}
          </p>
        {:else if queries.ownedAlbums.data || visibleSmart.length}
          {#if checking}<p role="status" class="p-2 text-center">{$t('loading')}</p>{/if}
          <Albums
            square={layout.square}
            flat={flat && hasRegular && !selectionMode}
            shuffleSeed={sorting.seed}
            oldest={sorting.value === 'oldest'}
            ratings={selectedRatings(ratings)}
            customAlbumIds={[...allAlbums, ...smartAlbums].map((album) => album.id)}
            smartAlbums={visibleSmart}
            {sharedById}
            {folders}
            {groupNames}
            ownedAlbums={media && !checking ? ownedAlbums.filter((a) => matchesMedia(a.id)) : ownedAlbums}
            sharedAlbums={media && !checking ? sharedAlbums.filter((a) => matchesMedia(a.id)) : sharedAlbums}
            userSettings={workspaceSettings}
            allowEdit
            {selectionMode}
            {selectedAlbumIds}
            onAlbumSelect={toggleAlbumSelection}
            bind:selectableAlbumIds
            {searchQuery}
            directory={directory.data}
            onEditHeading={editHeading}
            keysByGroup={directory.isError ? undefined : keysByGroup}
            navigation={groupName === null ? navigationGroups.map((group) => group.name) : [groupName]}
            {categoryId}
            {groupName}
            compact
            coversOnly={$albumViewSettings.coversOnly ?? true}
          >
            {#snippet groupTitle(name: string)}
              <h3 class="mt-5 border-b border-subtle pb-2 text-lg font-semibold">
                <button
                  type="button"
                  class="flex w-full items-center gap-2 text-start hover:text-primary"
                  draggable={!!name &&
                    !selectionMode &&
                    !sortingFolder &&
                    !!smartCatalog.data &&
                    !smartCatalog.isError &&
                    !directory.isError}
                  data-insert={insertion?.name === name ? (insertion.after ? 'after' : 'before') : undefined}
                  ondragstart={(event) => startGroupDrag(event, name)}
                  ondragover={(event) => hoverGroup(event, name)}
                  ondrop={(event) => dropGroup(event, name)}
                  ondragend={endGroupDrag}
                  data-group-title
                  ondragleave={() => (insertion = undefined)}
                  onclick={() => selectGroup(name)}
                >
                  {groupLabel(directory.data, name) || $t('ungrouped')}
                </button>
              </h3>
            {/snippet}
            {#snippet empty()}
              {#if media}
                {#if !mediaFailed}<p role="status" class="p-6 text-center">{$t('no_results')}</p>{/if}
              {:else if queries.ownedAlbums.data && !smartCatalog.isPending}<EmptyPlaceholder
                  text={$t('no_albums_message')}
                  onClick={() => createAlbumAndRedirect()}
                  class="mx-auto mt-10"
                />{/if}
            {/snippet}
          </Albums>
        {/if}
        {#if smartCatalog.isError}
          <div role="alert" class="flex items-center gap-2 py-3 text-sm">
            {$t('saved_searches')} · {$t('error_loading_albums')}
            <Button size="small" onclick={() => smartCatalog.refetch()}>{$t('retry')}</Button>
          </div>
        {/if}
      </div>
    </div>
  </div>
</UserPageLayout>

<style>
  [data-insert] {
    --offset: 2px;
    box-shadow: var(--offset) 0 var(--color-immich-primary);
  }
  [data-insert='before'] {
    --offset: -2px;
  }
  [data-group-title][data-insert] {
    box-shadow: 0 var(--offset) var(--color-immich-primary);
  }
  @media (min-width: 48rem) {
    [data-insert] {
      box-shadow: 0 var(--offset) var(--color-immich-primary);
    }
  }

  :global([data-album-hover]) {
    outline: 2px solid var(--color-immich-primary);
    outline-offset: -2px;
  }
</style>
