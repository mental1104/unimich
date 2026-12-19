<script lang="ts">
  import { headingReorder } from '#lib/actions/album-heading-order.ts';
  import AlbumCardGroup from '#lib/components/album-page/AlbumCardGroup.svelte';
  import AlbumsTable from '#lib/components/album-page/AlbumsTable.svelte';
  import SavedSearchCard from '#lib/components/search/SavedSearchCard.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { albumCategoryMutation, type AlbumCategoryState } from '#lib/queries/album-category.query.ts';
  import { getAlbumSortQuery } from '#lib/queries/album-sort.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import type { SearchPresetFolder } from '#lib/queries/search-preset.query.ts';
  import { handleDeleteAlbum, isAlbumEditor, isAlbumOwner } from '#lib/services/album.service.ts';
  import {
    AlbumFilter,
    AlbumGroupBy,
    AlbumSortBy,
    AlbumViewMode,
    SortOrder,
    albumViewSettings,
    customAlbumOrders,
    locale,
    type AlbumViewSettings,
  } from '#lib/stores/preferences.store.ts';
  import { albumBlocks, albumDrop, albumMatcher, categoryFor, mixedEntries } from '#lib/utils/album-directory.ts';
  import {
    getSelectedAlbumGroupOption,
    sortAlbums,
    stringToSortOrder,
    type AlbumGroup,
    type SmartAlbum,
  } from '#lib/utils/album-utils.ts';
  import { saveAlbumOrder } from '#lib/utils/browse-snapshot.ts';
  import { cardReorder, moveCard, type InsertSide } from '#lib/utils/card-order.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Button, Icon } from '@immich/ui';
  import { mdiDragVertical, mdiPencilOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { groupBy } from 'lodash-es';
  import { onMount, tick, type Snippet } from 'svelte';
  import { t } from 'svelte-i18n';

  interface Props {
    ownedAlbums?: AlbumResponseDto[];
    sharedAlbums?: AlbumResponseDto[];
    searchQuery?: string;
    userSettings: AlbumViewSettings;
    allowEdit?: boolean;
    showOwner?: boolean;
    albumGroupIds?: string[];
    selectionMode?: boolean;
    selectedAlbumIds?: string[];
    onAlbumSelect?: (albumId: string) => void;
    selectableAlbumIds?: string[];
    empty?: Snippet;
    directory?: AlbumCategoryState;
    categoryId?: string | null;
    /** 当前原分组名；null表示全部，空字符串表示未分组。 */
    groupName?: string | null;
    navigation?: string[];
    groupTitle?: Snippet<[string]>;
    keysByGroup?: ReadonlyMap<string, ReadonlySet<string>>;
    onEditHeading?: (heading: string, name: string) => void;
    customAlbumIds?: string[];
    smartAlbums?: SmartAlbum[];
    sharedById?: ReadonlyMap<string, AlbumResponseDto>;
    folders?: SearchPresetFolder[];
    groupNames?: string[];
    square?: boolean;
    flat?: boolean;
    oldest?: boolean;
    shuffleSeed?: number;
    ratings?: (number | null)[];
    compact?: boolean;
    coversOnly?: boolean;
  }

  let {
    ownedAlbums = [],
    sharedAlbums = [],
    searchQuery = '',
    userSettings,
    allowEdit = false,
    showOwner = false,
    // eslint-disable-next-line no-useless-assignment
    albumGroupIds = $bindable([]),
    selectionMode = false,
    selectedAlbumIds = [],
    onAlbumSelect,
    // eslint-disable-next-line no-useless-assignment
    selectableAlbumIds = $bindable([]),
    empty,
    directory,
    categoryId = null,
    groupName = null,
    navigation,
    groupTitle,
    keysByGroup,
    onEditHeading,
    customAlbumIds,
    smartAlbums = [],
    sharedById,
    folders = [],
    groupNames = [],
    square = false,
    flat = false,
    oldest,
    shuffleSeed,
    ratings,
    compact = false,
    coversOnly = false,
  }: Props = $props();

  interface AlbumGroupOption {
    [option: string]: (order: SortOrder, albums: AlbumResponseDto[]) => AlbumGroup[];
  }

  const groupOptions: AlbumGroupOption = {
    /** No grouping */
    [AlbumGroupBy.None]: (_, albums): AlbumGroup[] => {
      return [
        {
          id: $t('albums'),
          name: $t('albums'),
          albums,
        },
      ];
    },

    /** Group by year */
    [AlbumGroupBy.Year]: (order, albums): AlbumGroup[] => {
      const unknownYear = $t('unknown_year');
      const useStartDate = userSettings.sortBy === AlbumSortBy.OldestPhoto;

      const groupedByYear = groupBy(albums, (album) => {
        const date = useStartDate ? album.startDate : album.endDate;
        return date ? new Date(date).getFullYear() : unknownYear;
      });

      const sortSign = order === SortOrder.Desc ? -1 : 1;
      const sortedByYear = Object.entries(groupedByYear).sort(([a], [b]) => {
        // We make sure empty albums stay at the end of the list
        if (a === unknownYear) {
          return 1;
        }
        return b === unknownYear ? -1 : (Number.parseInt(a) - Number.parseInt(b)) * sortSign;
      });

      return sortedByYear.map(([year, albums]) => ({
        id: year,
        name: year,
        albums,
      }));
    },

    /** Group by owner */
    [AlbumGroupBy.Owner]: (order, albums): AlbumGroup[] => {
      const currentUserId = authManager.user.id;
      const groupedByOwnerIds = groupBy(albums, (album) => album.albumUsers[0].user.id);

      const sortSign = order === SortOrder.Desc ? -1 : 1;
      const sortedByOwnerNames = Object.entries(groupedByOwnerIds).sort(([ownerIdA, albumsA], [ownerIdB, albumsB]) => {
        // We make sure owned albums stay either at the beginning or the end
        // of the list
        if (ownerIdA === currentUserId) {
          return -sortSign;
        }
        if (ownerIdB === currentUserId) {
          return sortSign;
        }

        const ownerA = albumsA[0].albumUsers[0].user;
        const ownerB = albumsB[0].albumUsers[0].user;
        return ownerA.name.localeCompare(ownerB.name, $locale) * sortSign;
      });

      return sortedByOwnerNames.map(([ownerId, albums]) => ({
        id: ownerId,
        name: ownerId === currentUserId ? $t('my_albums') : albums[0].albumUsers[0].user.name,
        albums,
      }));
    },

    /** Group by the custom name stored on each album. */
    [AlbumGroupBy.Custom]: (order, albums): AlbumGroup[] => {
      const groupedByName = groupBy(albums, (album) => album.customGroupName?.trim() || '');
      const sortSign = order === SortOrder.Desc ? -1 : 1;
      const sortedGroups = Object.entries(groupedByName).sort(([a], [b]) => {
        if (!a) {
          return 1;
        }
        if (!b) {
          return -1;
        }
        return a.localeCompare(b, $locale) * sortSign;
      });

      return sortedGroups.map(([name, albums]) => ({
        id: `custom:${name || 'ungrouped'}`,
        name: name || $t('ungrouped'),
        albums,
      }));
    },
  };

  let albums = $derived.by(() => {
    switch (userSettings.filter) {
      case AlbumFilter.Owned: {
        return ownedAlbums;
      }
      case AlbumFilter.Shared: {
        return sharedAlbums;
      }
      default: {
        const nonOwnedAlbums = sharedAlbums.filter((album) => !isAlbumOwner(album));
        return nonOwnedAlbums.length > 0 ? ownedAlbums.concat(nonOwnedAlbums) : ownedAlbums;
      }
    }
  });
  // 大组和左栏分组同时限定结果，后续文字搜索和全选均沿用这一范围。
  const categoryAlbums = $derived(
    albums.filter(
      (album) =>
        (categoryId === null || categoryFor(directory, album.customGroupName) === categoryId) &&
        (groupName === null || (album.customGroupName?.trim() || '') === groupName),
    ),
  );
  const exclusions = $derived(directory && new Set(directory.timelineExclusions));
  const match = $derived(albumMatcher(searchQuery, directory, $t('ungrouped'), $t('album_category_default')));
  const filteredAlbums = $derived(categoryAlbums.filter((album) => match(album)));
  const filteredSmart = $derived(smartAlbums.filter((album) => match(album)));

  let albumGroupOption = $derived(getSelectedAlbumGroupOption(userSettings));
  let groupedAlbums = $derived.by(() => {
    const groupFunc = groupOptions[albumGroupOption] ?? groupOptions[AlbumGroupBy.None];
    const groupedAlbums = groupFunc(stringToSortOrder(userSettings.groupOrder), filteredAlbums);

    return groupedAlbums.map((group) => ({
      id: group.id,
      name: group.name,
      albums:
        userSettings.sortBy === AlbumSortBy.Custom
          ? group.albums
          : sortAlbums(group.albums, { sortBy: userSettings.sortBy, orderBy: userSettings.sortOrder }),
    }));
  });

  const custom = $derived(
    userSettings.sortBy === AlbumSortBy.Custom && albumGroupOption === AlbumGroupBy.None ? customAlbumIds : undefined,
  );
  const savedOrder = $derived(
    customAlbumIds ? [...new Set([...($customAlbumOrders[authManager.user.id] ?? []), ...customAlbumIds])] : [],
  );
  // 等待服务器确认时，两种视图共用同一份临时目录。请求失败后自动回到查询缓存。
  let pendingHeading = $state<{ group: string; order: string[] } | { id: string; heading: string; ids: string[] }>();
  async function reorder(source: string, target: string, side?: InsertSide) {
    if (savingHeadings) return;
    const drop = albumDrop(blocks, source, target);
    if (!drop) return;
    const { name, from, to, visible } = drop;
    const headingKeys = keysByGroup?.get(name);
    const next = moveCard(
      savedOrder,
      visible.map((album) => album.id),
      source,
      target,
      side,
    );
    if (next === savedOrder) return;
    const userId = authManager.user.id;
    function saveOrder() {
      if (authManager.user.id !== userId) return;
      void saveAlbumOrder(userId, next);
      if (!custom) $albumViewSettings.sortBy = AlbumSortBy.Custom;
    }
    if (from === to) return saveOrder();
    if (!name || !headingKeys?.has(source) || !headingKeys.has(target)) return;
    // 跨段移动先保存个人小标题，失败时保留原排序方式和卡片位置。
    savingHeadings = true;
    pendingHeading = { id: source, heading: to.heading, ids: next };
    try {
      await executeMutation(
        () => ({ ...albumCategoryMutation(), meta: { error: { toast: 'album_heading_failed' } } }),
        [{ method: 'PUT', groupName: name, keys: [source], heading: to.heading }],
        { onSuccess: saveOrder },
      );
    } finally {
      pendingHeading = undefined;
      savingHeadings = false;
    }
  }
  const metrics = createQuery(
    () =>
      getAlbumSortQuery(
        flat || filteredAlbums.length + filteredSmart.length < 2 ? [] : filteredSmart,
        userSettings.sortBy,
      ),
    () => queryClient,
  );
  const groupDrag = $derived(categoryId !== null && !selectionMode && !flat);
  const entries = $derived(
    mixedEntries(
      groupedAlbums[0]?.albums ?? [],
      filteredSmart,
      userSettings,
      $locale,
      pendingHeading && 'ids' in pendingHeading ? pendingHeading.ids : custom ? savedOrder : undefined,
      metrics.data?.values,
    ),
  );
  const displayDirectory = $derived.by(() => {
    if (!directory || !pendingHeading) return directory;
    if ('group' in pendingHeading)
      return {
        ...directory,
        headingOrders: { ...directory.headingOrders, [pendingHeading.group]: pendingHeading.order },
      };
    return { ...directory, headings: { ...directory.headings, [pendingHeading.id]: pendingHeading.heading } };
  });
  const blocks = $derived(albumBlocks(entries, navigation, displayDirectory));
  const directDrag = $derived(
    ((categoryId === '' && navigation) ||
      (keysByGroup && directory?.headings && blocks.some((block) => block.sections.length > 1))) &&
      albumGroupOption === AlbumGroupBy.None &&
      customAlbumIds,
  );
  const onMove = $derived((custom || directDrag) && !selectionMode && !flat ? reorder : undefined);
  let savingHeadings = $state(false);
  /** 根据原分组名重新获取当前可见段，避免连续拖动沿用旧顺序。 */
  async function moveHeading(name: string, source: string, target: string) {
    const block = blocks.find((item) => item.name === name);
    const headingKeys = keysByGroup?.get(name);
    if (!block || selectionMode || !directory?.headings || !headingKeys || savingHeadings || source === target) return;
    const { order: headingOrder, visible: visibleHeadings } = block;
    const all = new Set(
      [...headingKeys].map((key) => directory.headings?.[key]).filter((name): name is string => !!name),
    );
    if (!all.has(source) || !all.has(target)) return;
    // 先还原完整顺序，再仅替换可见的小标题，避免搜索时挪动隐藏项。
    const base = [...new Set([...headingOrder.filter((name) => all.has(name)), ...visibleHeadings, ...all])];
    const headings = moveCard(base, visibleHeadings, source, target);
    if (headings === base) return;
    savingHeadings = true;
    const focused = document.activeElement;
    pendingHeading = { group: name, order: headings };
    try {
      await executeMutation(
        () => ({ ...albumCategoryMutation(), meta: { error: { toast: 'album_heading_order_failed' } } }),
        [{ method: 'PUT', groupName: name, headings }],
      );
    } finally {
      pendingHeading = undefined;
      savingHeadings = false;
      await tick();
      if (
        focused instanceof HTMLButtonElement &&
        focused.dataset.headingHandle === source &&
        document.activeElement === document.body &&
        focused.isConnected
      ) {
        focused.focus({ preventScroll: true });
      }
    }
  }
  // TODO get rid of this
  $effect(() => {
    albumGroupIds = groupedAlbums.map(({ id }) => id);
  });

  $effect(() => {
    selectableAlbumIds = [...filteredAlbums.filter(isAlbumEditor), ...filteredSmart].map(({ id }) => id);
  });

  onMount(async () => {
    if (allowEdit) {
      await removeAlbumsIfEmpty();
    }
  });

  const removeAlbumsIfEmpty = async () => {
    const albumsToRemove = ownedAlbums.filter((album) => album.assetCount === 0 && !album.albumName);
    await Promise.allSettled(albumsToRemove.map((album) => handleDeleteAlbum(album, { prompt: false, notify: false })));
  };
</script>

{#snippet smartCard(entry: SmartAlbum)}
  <svelte:boundary>
    <SavedSearchCard
      {exclusions}
      preset={entry.preset}
      sharedAlbum={entry.preset.sharedAlbumId ? sharedById?.get(entry.preset.sharedAlbumId) : undefined}
      {folders}
      {groupNames}
      list={userSettings.view === AlbumViewMode.List}
      {coversOnly}
      selecting={selectionMode}
      selected={selectedAlbumIds.includes(entry.id)}
      toggle={() => onAlbumSelect?.(entry.id)}
    />
    {#snippet failed(_, reset)}<div role="alert">
        {entry.albumName} · {$t('error_loading_albums')}
        <Button size="small" onclick={reset}>{$t('retry')}</Button>
      </div>{/snippet}
  </svelte:boundary>
{/snippet}
{#if filteredAlbums.length > 0 || (!flat && filteredSmart.length > 0)}
  {#if metrics.isFetching}<p class="mt-2 text-sm text-subtle" role="status">{$t('loading')}</p>
  {:else if metrics.isError || metrics.data?.failed}<button
      type="button"
      class="mt-2 text-sm text-immich-primary dark:text-immich-dark-primary"
      onclick={() => metrics.refetch()}>{$t('errors.something_went_wrong')} · {$t('retry')}</button
    >{/if}
  {#if onMove && entries.length > 1}<p class="mt-2 text-sm text-subtle">
      {$t('drag_to_reorder')}
    </p>{/if}
  {#if flat}
    {#key JSON.stringify([filteredAlbums.map((a) => a.id), ratings, shuffleSeed, oldest])}
      <SearchResults
        embedded
        {square}
        collection={{ albumIds: filteredAlbums.map((a) => a.id), ratings, shuffleSeed, oldest }}
        searchTerms={{}}
      />
    {/key}
  {:else}
    {#each blocks as block (block.name)}
      <div data-heading-list={block.name}>
        {#if navigation && groupName === null}{@render groupTitle?.(block.name)}{/if}
        {#snippet sectionHeading(heading: string)}
          <div class="group mt-5 -mb-1 flex items-center gap-2">
            <h3 class="min-w-0 text-base font-semibold wrap-anywhere text-immich-fg dark:text-immich-dark-fg">
              {#if keysByGroup?.has(block.name) && !selectionMode && block.visible.length > 1}
                <button
                  type="button"
                  use:headingReorder={(source, target) => moveHeading(block.name, source, target)}
                  data-heading-handle={heading}
                  class="flex min-h-9 max-w-full touch-none items-center gap-1 rounded-md pe-2 text-start select-none hover:bg-subtle hover:text-immich-primary focus-visible:outline-2 focus-visible:outline-primary active:cursor-grabbing enabled:cursor-grab disabled:cursor-wait dark:hover:text-immich-dark-primary"
                  disabled={savingHeadings}
                  aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
                  title={$t('album_heading_reorder')}
                  ><span class="shrink-0 text-gray-500 dark:text-gray-300"
                    ><Icon icon={mdiDragVertical} size="20" /></span
                  >{heading}</button
                >
              {:else}{heading}{/if}
            </h3>
            {#if onEditHeading && !selectionMode}
              <button
                type="button"
                aria-label={$t('album_heading_edit')}
                title={$t('album_heading_edit')}
                class="shrink-0 rounded-full p-1.5 text-gray-500 hover:bg-subtle hover:text-immich-primary focus-visible:opacity-100 dark:text-gray-300 dark:hover:text-immich-dark-primary [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100"
                onclick={() => onEditHeading?.(heading, block.name)}><Icon icon={mdiPencilOutline} size="16" /></button
              >
            {/if}
            <span class="min-w-4 grow border-t border-gray-200 dark:border-zinc-700"></span>
          </div>
        {/snippet}

        {#if userSettings.view === AlbumViewMode.Cover}
          <!-- Album Cards -->
          {#if albumGroupOption === AlbumGroupBy.None}
            <div class="album-sections contents" use:cardReorder={onMove}>
              {#each block.sections as section (section.heading)}
                {#if section.heading}{@render sectionHeading(section.heading)}{/if}
                <AlbumCardGroup
                  {exclusions}
                  {onMove}
                  {groupDrag}
                  albums={section.albums}
                  {smartCard}
                  {showOwner}
                  showDateRange
                  showItemCount
                  {selectionMode}
                  {selectedAlbumIds}
                  {onAlbumSelect}
                  {compact}
                  {coversOnly}
                />
              {/each}
            </div>
          {:else}
            {#each groupedAlbums as albumGroup (albumGroup.id)}
              <AlbumCardGroup
                {exclusions}
                {groupDrag}
                albums={albumGroup.albums}
                group={albumGroup}
                {showOwner}
                showDateRange
                showItemCount
                {selectionMode}
                {selectedAlbumIds}
                {onAlbumSelect}
                {compact}
                {coversOnly}
              />
            {/each}
          {/if}
        {:else if userSettings.view === AlbumViewMode.List}
          <!-- Album Table -->
          <AlbumsTable
            {exclusions}
            {onMove}
            {groupDrag}
            sections={block.sections}
            {sectionHeading}
            {smartCard}
            {groupedAlbums}
            {albumGroupOption}
            {selectionMode}
            {selectedAlbumIds}
            {onAlbumSelect}
          />
        {/if}
      </div>
    {/each}
  {/if}
{:else if albums.length > 0 || smartAlbums.length > 0}
  <p class="py-16 text-center text-immich-fg/70 dark:text-immich-dark-fg/70">{$t('no_albums_found')}</p>
{:else}
  <!-- Empty Message -->
  {@render empty?.()}
{/if}

<style>
  .album-sections :global([data-insert-side='before']:dir(ltr)),
  .album-sections :global([data-insert-side='after']:dir(rtl)) {
    box-shadow: inset 3px 0 var(--color-immich-primary);
  }
  .album-sections :global([data-insert-side='after']:dir(ltr)),
  .album-sections :global([data-insert-side='before']:dir(rtl)) {
    box-shadow: inset -3px 0 var(--color-immich-primary);
  }
</style>
