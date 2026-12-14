<script lang="ts">
  import Dropdown from '#lib/elements/Dropdown.svelte';
  import GroupTab from '#lib/elements/GroupTab.svelte';
  import SearchBar from '#lib/elements/SearchBar.svelte';
  import AddUsersModal from '#lib/modals/AddUsersModal.svelte';
  import BulkAlbumCustomGroupModal from '#lib/modals/BulkAlbumCustomGroupModal.svelte';
  import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { handleAddUsersToAlbums, handleDeleteAlbums, isAlbumOwner } from '#lib/services/album.service.ts';
  import { AlbumFilter, AlbumSortBy, SortOrder, albumViewSettings } from '#lib/stores/preferences.store.ts';
  import {
    createAlbumAndRedirect,
    findFilterOption,
    findSortOptionMetadata,
    sortOptionsMetadata,
    type AlbumSortOptionMetadata,
  } from '#lib/utils/album-utils.ts';
  import type { photoOrder } from '#lib/utils/photo-order.svelte.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Button, Text, modalManager } from '@immich/ui';
  import {
    mdiArrowDownThin,
    mdiArrowUpThin,
    mdiCheckboxMultipleMarkedOutline,
    mdiDrag,
    mdiFolderEditOutline,
    mdiPlusBoxOutline,
    mdiShareVariantOutline,
    mdiShuffleVariant,
    mdiTrashCanOutline,
  } from '@mdi/js';
  import { t } from 'svelte-i18n';

  interface Props {
    flat?: boolean;
    sorting: ReturnType<typeof photoOrder>;
    selectableAlbumIds: string[];
    selectedAlbumIds: string[];
    selectedAlbums: AlbumResponseDto[];
    selectedPresets?: SearchPreset[];
    categoryId?: string;
    groupNames?: string[];
    selectionMode: boolean;
    searchQuery: string;
    onSearch: (options: { force?: boolean }) => void;
    onCustomSort: () => void;
    onReset: () => void;
    onSelectAll: () => void;
    onSetSelectionMode: (enabled: boolean) => void;
    onClearSelection: () => void;
    onSetHeading?: () => void;
  }

  let {
    flat = false,
    sorting,
    selectableAlbumIds,
    selectedAlbumIds,
    selectedAlbums,
    selectedPresets = [],
    categoryId,
    groupNames = [],
    selectionMode,
    searchQuery = $bindable(),
    onCustomSort,
    onSearch,
    onReset,
    onSelectAll,
    onSetSelectionMode,
    onClearSelection,
    onSetHeading,
  }: Props = $props();

  const flipOrdering = (ordering: string) => {
    return ordering === SortOrder.Asc ? SortOrder.Desc : SortOrder.Asc;
  };

  const handleChangeAlbumFilter = (filter: string, defaultFilter: AlbumFilter) => {
    $albumViewSettings.filter =
      Object.keys(albumFilterNames).find((key) => albumFilterNames[key as AlbumFilter] === filter) ?? defaultFilter;
  };

  const handleChangeSortBy = ({ id, defaultOrder }: AlbumSortOptionMetadata) => {
    if (id === AlbumSortBy.Custom) {
      onCustomSort();
      $albumViewSettings.sortBy = id;
      return;
    }
    if ($albumViewSettings.sortBy === id) {
      $albumViewSettings.sortOrder = flipOrdering($albumViewSettings.sortOrder);
    } else {
      $albumViewSettings.sortBy = id;
      $albumViewSettings.sortOrder = defaultOrder;
    }
  };

  let albumFilterNames: Record<AlbumFilter, string> = $derived({
    [AlbumFilter.All]: $t('all'),
    [AlbumFilter.Owned]: $t('owned'),
    [AlbumFilter.Shared]: $t('shared'),
  });

  let selectedFilterOption = $derived(albumFilterNames[findFilterOption($albumViewSettings.filter)]);
  const custom: AlbumSortOptionMetadata = { id: AlbumSortBy.Custom, defaultOrder: SortOrder.Asc, columnStyle: '' };
  let selectedSortOption = $derived(
    $albumViewSettings.sortBy === AlbumSortBy.Custom ? custom : findSortOptionMetadata($albumViewSettings.sortBy),
  );
  let sortIcon = $derived($albumViewSettings.sortOrder === SortOrder.Desc ? mdiArrowDownThin : mdiArrowUpThin);
  let allVisibleSelected = $derived(
    selectableAlbumIds.length > 0 && selectableAlbumIds.every((id) => selectedAlbumIds.includes(id)),
  );

  const openBulkCustomGroupModal = () => {
    void modalManager.show(BulkAlbumCustomGroupModal, {
      albumIds: selectedAlbums.map((a) => a.id),
      selectedPresets,
      categoryId,
      groupNames,
      onDone: onClearSelection,
    });
  };

  let ownedSelectedAlbums = $derived(
    selectedAlbumIds.length === selectedAlbums.length ? selectedAlbums.filter(isAlbumOwner) : [],
  );
  const openBulkShareModal = () => {
    const albums = ownedSelectedAlbums;
    if (albums.length === 0) return;
    const presentInEveryAlbum = albums[0].albumUsers
      .map(({ user }) => user.id)
      .filter((userId) => albums.every((album) => album.albumUsers.some(({ user }) => user.id === userId)));
    void modalManager.show(AddUsersModal, {
      title: $t('bulk_album_share_title', { values: { count: albums.length } }),
      description: $t('bulk_album_share_description', { values: { count: albums.length } }),
      excludedUserIds: presentInEveryAlbum,
      onAddUsers: (users) => handleAddUsersToAlbums(albums, users),
    });
  };

  let albumSortByNames: Record<AlbumSortBy, string> = $derived({
    [AlbumSortBy.Custom]: $t('sort_custom'),
    [AlbumSortBy.Title]: $t('sort_title'),
    [AlbumSortBy.ItemCount]: $t('sort_items'),
    [AlbumSortBy.DateModified]: $t('sort_modified'),
    [AlbumSortBy.DateCreated]: $t('sort_created'),
    [AlbumSortBy.MostRecentPhoto]: $t('sort_recent'),
    [AlbumSortBy.OldestPhoto]: $t('sort_oldest'),
  });
</script>

<!-- Filter Albums by Sharing Status (All, Owned, Shared) -->
<div class="h-10">
  <GroupTab
    label={$t('show_albums')}
    filters={Object.values(albumFilterNames)}
    selected={selectedFilterOption}
    onSelect={(selected) => handleChangeAlbumFilter(selected, AlbumFilter.All)}
  />
</div>

<Button
  leadingIcon={mdiCheckboxMultipleMarkedOutline}
  aria-label={$t(selectionMode ? 'cancel_album_selection' : 'select_albums')}
  title={$t(selectionMode ? 'cancel_album_selection' : 'select_albums')}
  onclick={() => onSetSelectionMode(!selectionMode)}
  size="small"
  variant="ghost"
  color="secondary"
>
  <Text class="hidden md:block">{$t(selectionMode ? 'cancel_album_selection' : 'select_albums')}</Text>
</Button>

{#if selectionMode}
  <Button
    leadingIcon={mdiCheckboxMultipleMarkedOutline}
    aria-label={$t(allVisibleSelected ? 'deselect_all_filtered_albums' : 'select_all_filtered_albums')}
    title={$t(allVisibleSelected ? 'deselect_all_filtered_albums' : 'select_all_filtered_albums')}
    onclick={onSelectAll}
    disabled={selectableAlbumIds.length === 0}
    size="small"
    variant="ghost"
    color="secondary"
  >
    <Text class="hidden md:block"
      >{$t(allVisibleSelected ? 'deselect_all_filtered_albums' : 'select_all_filtered_albums')}</Text
    >
  </Button>
{/if}

{#if selectedAlbumIds.length > 0}
  <Button
    leadingIcon={mdiFolderEditOutline}
    aria-label={$t('set_custom_group_count', { values: { count: selectedAlbumIds.length } })}
    title={$t('set_custom_group_count', { values: { count: selectedAlbumIds.length } })}
    onclick={openBulkCustomGroupModal}
    size="small"
    variant="ghost"
    color="secondary"
  >
    <Text class="hidden md:block">{$t('set_custom_group_count', { values: { count: selectedAlbumIds.length } })}</Text>
  </Button>
{/if}

{#if selectionMode && onSetHeading}
  <Button size="small" variant="ghost" onclick={onSetHeading}>{$t('album_heading_set')}</Button>
{/if}

{#if ownedSelectedAlbums.length > 0}
  <Button
    leadingIcon={mdiShareVariantOutline}
    aria-label={$t('bulk_album_share_button', { values: { count: ownedSelectedAlbums.length } })}
    title={$t('bulk_album_share_button', { values: { count: ownedSelectedAlbums.length } })}
    onclick={openBulkShareModal}
    size="small"
    variant="ghost"
    color="secondary"
  >
    <Text class="hidden md:block"
      >{$t('bulk_album_share_button', { values: { count: ownedSelectedAlbums.length } })}</Text
    >
  </Button>
  <Button
    leadingIcon={mdiTrashCanOutline}
    aria-label={$t('bulk_album_delete_button', { values: { count: ownedSelectedAlbums.length } })}
    title={$t('bulk_album_delete_button', { values: { count: ownedSelectedAlbums.length } })}
    onclick={() => void handleDeleteAlbums(ownedSelectedAlbums)}
    size="small"
    variant="ghost"
    color="secondary"
  >
    <Text class="hidden md:block"
      >{$t('bulk_album_delete_button', { values: { count: ownedSelectedAlbums.length } })}</Text
    >
  </Button>
{/if}

<!-- Search Albums -->
<div class="order-first h-10 w-full sm:order-0 sm:w-60 sm:grow">
  <SearchBar
    placeholder={$t('search_albums_and_groups')}
    bind:name={searchQuery}
    {onSearch}
    {onReset}
    showLoadingSpinner={false}
  />
</div>

<!-- Create Album -->
<Button
  leadingIcon={mdiPlusBoxOutline}
  onclick={() => createAlbumAndRedirect()}
  size="small"
  variant="ghost"
  color="secondary"
>
  <p class="hidden md:block">{$t('create_album')}</p>
</Button>

{#if flat}
  <Dropdown
    title={$t('display_order')}
    options={['newest_first', 'oldest_first', 'shuffle']}
    selectedOption={sorting.value === 'random'
      ? 'shuffle'
      : sorting.value === 'oldest'
        ? 'oldest_first'
        : 'newest_first'}
    onSelect={(option) => {
      sorting.select(option === 'shuffle' ? 'random' : option === 'oldest_first' ? 'oldest' : 'latest');
    }}
    render={(option) => ({
      title: option === 'shuffle' ? $t('shuffle') : option === 'oldest_first' ? $t('oldest_first') : $t('newest_first'),
      icon: option === 'shuffle' ? mdiShuffleVariant : option === 'oldest_first' ? mdiArrowUpThin : mdiArrowDownThin,
    })}
  />
{:else}
  <Dropdown
    title={$t('sort_albums_by')}
    triggerLabel={$t('media_ai_catalog.sort')}
    hideTextOnSmallScreen={false}
    options={[...sortOptionsMetadata, custom]}
    selectedOption={selectedSortOption}
    onSelect={handleChangeSortBy}
    render={({ id }) => ({
      title: albumSortByNames[id],
      icon: id === AlbumSortBy.Custom ? mdiDrag : sortIcon,
    })}
  />
{/if}
