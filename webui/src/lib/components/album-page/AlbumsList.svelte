<script lang="ts">
  import AlbumCardGroup from '#lib/components/album-page/AlbumCardGroup.svelte';
  import AlbumsTable from '#lib/components/album-page/AlbumsTable.svelte';
  import SavedSearchCard from '#lib/components/search/SavedSearchCard.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import type { AlbumCategoryState } from '#lib/queries/album-category.query.ts';
  import type { SearchPresetFolder } from '#lib/queries/search-preset.query.ts';
  import { handleDeleteAlbum, isAlbumEditor, isAlbumOwner } from '#lib/services/album.service.ts';
  import {
    AlbumFilter,
    AlbumGroupBy,
    AlbumSortBy,
    AlbumViewMode,
    SortOrder,
    customAlbumOrders,
    locale,
    type AlbumViewSettings,
  } from '#lib/stores/preferences.store.ts';
  import { moveAlbum, orderAlbums } from '#lib/utils/album-order.ts';
  import {
    getSelectedAlbumGroupOption,
    sortAlbums,
    stringToSortOrder,
    type AlbumGroup,
    type SmartAlbum,
  } from '#lib/utils/album-utils.ts';
  import { normalizeSearchString } from '#lib/utils/string-utils.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Button } from '@immich/ui';
  import { groupBy } from 'lodash-es';
  import { onMount, type Snippet } from 'svelte';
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
    customAlbumIds?: string[];
    smartAlbums?: SmartAlbum[];
    folders?: SearchPresetFolder[];
    groupNames?: string[];
    flat?: boolean;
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
    customAlbumIds,
    smartAlbums = [],
    folders = [],
    groupNames = [],
    flat = false,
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
  const normalizedSearchQuery = $derived(normalizeSearchString(searchQuery));
  /** @param groupName 原分组名。@returns 个人归属；空字符串表示虚拟默认大组。 */
  function categoryFor(groupName: string | null | undefined) {
    return directory?.groups.find((group) => group.groupName === (groupName?.trim() || ''))?.categoryId ?? '';
  }
  // 大组和左栏分组同时限定结果，后续文字搜索和全选均沿用这一范围。
  const categoryAlbums = $derived(
    albums.filter(
      (album) =>
        (categoryId === null || categoryFor(album.customGroupName) === categoryId) &&
        (groupName === null || (album.customGroupName?.trim() || '') === groupName),
    ),
  );
  function matches<T extends { albumName: string; description?: string; customGroupName?: string | null }>(items: T[]) {
    return normalizedSearchQuery
      ? items.filter(
          ({ albumName, description = '', customGroupName }) =>
            normalizeSearchString(albumName).includes(normalizedSearchQuery) ||
            normalizeSearchString(description).includes(normalizedSearchQuery) ||
            normalizeSearchString(customGroupName?.trim() || $t('ungrouped')).includes(normalizedSearchQuery) ||
            (directory &&
              normalizeSearchString(
                directory?.categories.find((category) => category.id === categoryFor(customGroupName))?.name ??
                  $t('album_category_default'),
              ).includes(normalizedSearchQuery)),
        )
      : items;
  }
  const filteredAlbums = $derived(matches(categoryAlbums));
  const filteredSmart = $derived(matches(smartAlbums));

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
    custom ? [...new Set([...($customAlbumOrders[authManager.user.id] ?? []), ...custom])] : [],
  );
  function reorder(source: string, target: string) {
    $customAlbumOrders[authManager.user.id] = moveAlbum(
      savedOrder,
      entries.map((a) => a.id),
      source,
      target,
    );
  }
  const onMove = $derived(custom && !selectionMode && !flat ? reorder : undefined);
  const entries = $derived.by(() => {
    const regular = groupedAlbums[0]?.albums ?? [];
    if (custom) return orderAlbums([...regular, ...filteredSmart], savedOrder);
    if (filteredSmart.length === 0) return regular;
    const result = [...regular, ...filteredSmart];
    if (userSettings.sortBy === AlbumSortBy.Title) {
      const sign = stringToSortOrder(userSettings.sortOrder) === SortOrder.Desc ? -1 : 1;
      result.sort((a, b) => sign * a.albumName.localeCompare(b.albumName, $locale));
    }
    return result;
  });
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
      preset={entry.preset}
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
  {#if onMove && entries.length > 1}<p class="mt-2 text-sm text-subtle">{$t('drag_to_reorder')}</p>{/if}
  {#if flat}
    {#key filteredAlbums.map((a) => a.id).join(',')}
      <SearchResults embedded collection={{ albumIds: filteredAlbums.map((a) => a.id) }} searchTerms={{}} />
    {/key}
  {:else if userSettings.view === AlbumViewMode.Cover}
    <!-- Album Cards -->
    {#if albumGroupOption === AlbumGroupBy.None}
      <AlbumCardGroup
        {onMove}
        albums={entries}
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
    {:else}
      {#each groupedAlbums as albumGroup (albumGroup.id)}
        <AlbumCardGroup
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
      {onMove}
      {entries}
      {smartCard}
      {groupedAlbums}
      {albumGroupOption}
      {selectionMode}
      {selectedAlbumIds}
      {onAlbumSelect}
    />
  {/if}
{:else if albums.length > 0 || smartAlbums.length > 0}
  <p class="py-16 text-center text-immich-fg/70 dark:text-immich-dark-fg/70">{$t('no_albums_found')}</p>
{:else}
  <!-- Empty Message -->
  {@render empty?.()}
{/if}
