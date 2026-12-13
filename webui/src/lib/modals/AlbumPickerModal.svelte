<script lang="ts">
  import { initInput } from '#lib/actions/focus.ts';
  import {
    AlbumModalRowConverter,
    AlbumModalRowType,
    isSelectableRowType,
  } from '#lib/components/shared-components/album-selection/album-selection-utils.ts';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { createAlbumMutation, getAllAlbumsQuery, updateAlbumInfoMutation } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
  import { ensureAlbumGroup } from '#lib/services/album-group.service.ts';
  import { albumViewSettings } from '#lib/stores/preferences.store.ts';
  import { categoryFor, groupLabel } from '#lib/utils/album-directory.ts';
  import { type AlbumResponseDto } from '@immich/sdk';
  import { Button, Icon, Modal, ModalBody, ModalFooter, Text } from '@immich/ui';
  import { mdiKeyboardReturn } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import AlbumListItem from '../components/asset-viewer/AlbumListItem.svelte';
  import NewAlbumListItem from '../components/shared-components/album-selection/NewAlbumListItem.svelte';

  type Props = {
    onClose: (albums?: AlbumResponseDto[]) => void;
    selectedItemsCount?: number;
  };

  let { onClose, selectedItemsCount }: Props = $props();

  const queries = {
    albums: createQuery(getAllAlbumsQuery, () => queryClient),
  };
  const directory = createQuery(
    () => ({ ...getAlbumCategoriesQuery(), enabled: selectedItemsCount !== undefined }),
    () => queryClient,
  );
  const catalog = createQuery(
    () => ({ ...getSearchCatalogQuery(), enabled: selectedItemsCount !== undefined }),
    () => queryClient,
  );
  let chosen = $state<string | null>(null);
  const category = $derived(
    selectedItemsCount === undefined
      ? null
      : directory.data?.categories.length === 0
        ? ''
        : chosen === 'all' || chosen === '' || directory.data?.categories.some((c) => c.id === chosen)
          ? chosen
          : null,
  );
  const partitions = $derived(
    new Map(
      [{ id: '', name: $t('album_category_default') }, ...(directory.data?.categories ?? [])].map(
        ({ id, name }, index) => [id, { name, index }],
      ),
    ),
  );
  let group = $state<string | null>(null);
  let creating = $state(false);
  const all = $derived(queries.albums.data ?? []);
  const keys = $derived([
    ...new Set([
      ...all.map((a) => a.customGroupName?.trim() || ''),
      ...(catalog.data?.folders ?? []).map((f) => f.name.trim()),
    ]),
  ]);
  const groups = $derived(keys.filter((key) => categoryFor(directory.data, key) === category));
  const albums = $derived(
    category === null || category === 'all'
      ? all
      : all.filter(
          (a) =>
            categoryFor(directory.data, a.customGroupName) === category &&
            (group === null || (a.customGroupName?.trim() || '') === group),
        ),
  );
  const recentAlbums = $derived(
    [...albums].sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt)).slice(0, 3),
  );
  const loading = $derived(
    queries.albums.isPending ||
      (selectedItemsCount !== undefined && (directory.isPending || (category && catalog.isPending))),
  );
  let search = $state('');
  let selectedRowIndex: number = $state(-1);

  const multiSelectedAlbumIds: string[] = $state([]);
  const multiSelectActive = $derived(multiSelectedAlbumIds.length > 0);

  const rowConverter = new AlbumModalRowConverter($albumViewSettings.sortBy, $albumViewSettings.sortOrder);
  const albumModalRows = $derived(
    rowConverter.toModalRows(search, recentAlbums, albums, selectedRowIndex, multiSelectedAlbumIds, category !== 'all'),
  );
  const selectableRowCount = $derived(albumModalRows.filter((row) => isSelectableRowType(row.type)).length);

  function switchScope(id: string, key: string | null = null) {
    chosen = id;
    group = key;
    search = '';
    selectedRowIndex = -1;
    multiSelectedAlbumIds.length = 0;
  }

  async function onNewAlbum(name: string) {
    if (creating || category === 'all' || (category && catalog.isError)) return;
    creating = true;
    try {
      let key: string | null | undefined = group;
      if (category !== null && key === null && categoryFor(directory.data, '') !== category) {
        if (!directory.data || !catalog.data) return;
        key = await ensureAlbumGroup(directory.data, keys, category, $t('ungrouped'));
        if (key === undefined) return;
      }
      const album = await executeMutation(createAlbumMutation, [{ createAlbumDto: { albumName: name } }]);
      if (!album) return;
      if (key) {
        const updated = await executeMutation(updateAlbumInfoMutation, [
          { id: album.id, updateAlbumDto: { customGroupName: key } },
        ]);
        if (updated) onClose([updated]);
      } else onClose([album]);
    } finally {
      creating = false;
    }
  }

  const handleAlbumClick = (album?: AlbumResponseDto) => {
    if (multiSelectActive) {
      handleMultiSelect(album);
      return;
    }
    if (album) {
      onClose([album]);
      return;
    }
    onClose();
  };

  const handleMultiSelect = (album?: AlbumResponseDto) => {
    const selectedAlbum = album ?? albumModalRows.find(({ selected }) => selected)?.album;

    if (!selectedAlbum) {
      return;
    }

    const index = multiSelectedAlbumIds.indexOf(selectedAlbum.id);
    if (index === -1) {
      multiSelectedAlbumIds.push(selectedAlbum.id);
      return;
    }
    multiSelectedAlbumIds.splice(index, 1);
  };

  const handleMultiSubmit = () => {
    const selectedAlbums = new Set(albums.filter(({ id }) => multiSelectedAlbumIds.includes(id)));
    if (selectedAlbums.size > 0) {
      onClose([...selectedAlbums]);
    } else {
      onClose();
    }
  };

  const onEnter = async () => {
    const item = albumModalRows.find(({ selected }) => selected);
    if (!item) {
      return;
    }

    switch (item.type) {
      case AlbumModalRowType.NEW_ALBUM: {
        await onNewAlbum(search);
        break;
      }
      case AlbumModalRowType.ALBUM_ITEM: {
        if (multiSelectActive) {
          handleMultiSubmit();
          break;
        }
        if (item.album) {
          onClose([item.album]);
        }
        break;
      }
      // no default
    }

    selectedRowIndex = -1;
  };

  const onkeydown = async (e: KeyboardEvent) => {
    switch (e.key) {
      case 'ArrowUp': {
        e.preventDefault();
        if (selectedRowIndex > 0) {
          selectedRowIndex--;
        } else {
          selectedRowIndex = selectableRowCount - 1;
        }
        break;
      }
      case 'ArrowDown': {
        e.preventDefault();
        if (selectedRowIndex < selectableRowCount - 1) {
          selectedRowIndex++;
        } else {
          selectedRowIndex = 0;
        }
        break;
      }
      case 'Enter': {
        e.preventDefault();
        await onEnter();
        break;
      }
      case 'Control': {
        // eslint-disable-next-line unicorn/no-late-event-control
        e.preventDefault();
        handleMultiSelect();
        break;
      }
      default: {
        selectedRowIndex = -1;
      }
    }
  };

  const title = $derived(
    selectedItemsCount === undefined
      ? $t('select_albums')
      : $t('add_to_album_item_count', { values: { count: selectedItemsCount } }),
  );
</script>

<Modal {title} {onClose} size="small">
  <ModalBody>
    {#if selectedItemsCount !== undefined && directory.isError}
      <Button onclick={() => directory.refetch()}>{$t('album_categories_retry')}</Button>
    {:else}
      {#if selectedItemsCount !== undefined && directory.data?.categories.length}
        <div class="flex flex-wrap gap-2 px-5 py-3">
          <label class="flex min-w-0 grow flex-col gap-1 text-sm"
            >{$t('album_target_category')}
            <select
              class="rounded-lg border bg-transparent p-2"
              disabled={creating}
              value={category ?? 'choose'}
              onchange={(event) => switchScope(event.currentTarget.value)}
            >
              <option disabled value="choose">{$t('select')}</option>
              <option value="all">{$t('album_all_categories')}</option>
              <option value="">{$t('album_category_default')}</option>
              {#each directory.data.categories as item (item.id)}<option value={item.id}>{item.name}</option>{/each}
            </select>
          </label>
          {#if category !== null && groups.length > 0}
            <label class="flex min-w-0 grow flex-col gap-1 text-sm"
              >{$t('group_custom')}
              <select
                class="rounded-lg border bg-transparent p-2"
                disabled={creating}
                value={group === null ? -1 : groups.indexOf(group)}
                onchange={(event) => switchScope(category ?? '', groups[Number(event.currentTarget.value)] ?? null)}
              >
                <option value={-1}>{$t('album_all_groups')}</option>
                {#each groups as key, i (key)}<option value={i}
                    >{groupLabel(directory.data, key) || $t('ungrouped')}</option
                  >{/each}
              </select>
            </label>
          {/if}
        </div>
      {/if}
      {#if selectedItemsCount === undefined || category !== null}
        <div class="mb-2 flex max-h-100 flex-col" inert={creating}>
          {#if loading}
            <!-- eslint-disable-next-line svelte/require-each-key -->
            {#each { length: 3 } as _}
              <div class="flex animate-pulse gap-4 px-6 py-2">
                <div class="size-12 rounded-xl bg-slate-200"></div>
                <div class="flex flex-col items-start justify-center gap-2">
                  <span class="h-4 w-36 animate-pulse bg-slate-200"></span>
                  <div class="flex animate-pulse gap-1">
                    <span class="h-3 w-8 bg-slate-200"></span>
                    <span class="h-3 w-20 bg-slate-200"></span>
                  </div>
                </div>
              </div>
            {/each}
          {:else}
            <input
              class="border-b-4 border-immich-bg px-6 py-2 text-2xl focus:border-immich-primary dark:border-immich-dark-gray dark:focus:border-immich-dark-primary"
              placeholder={$t('search')}
              {onkeydown}
              bind:value={search}
              use:initInput
            />
            <div class="immich-scrollbar overflow-y-auto">
              <!-- eslint-disable-next-line svelte/require-each-key -->
              {#each albumModalRows as row}
                {#if row.type === AlbumModalRowType.NEW_ALBUM}
                  {#if category && catalog.isError}<Button onclick={() => catalog.refetch()}>{$t('retry')}</Button
                    >{:else}<NewAlbumListItem selected={row.selected || false} {onNewAlbum} searchQuery={search} />{/if}
                {:else if row.type === AlbumModalRowType.SECTION}
                  <p class="px-5 py-3 text-xs">{row.text}</p>
                {:else if row.type === AlbumModalRowType.MESSAGE}
                  <p class="px-5 py-1 text-sm">{row.text}</p>
                {:else if row.type === AlbumModalRowType.ALBUM_ITEM && row.album}
                  <AlbumListItem
                    album={row.album}
                    partition={selectedItemsCount !== undefined && partitions.size > 1
                      ? partitions.get(categoryFor(directory.data, row.album.customGroupName))
                      : undefined}
                    selected={row.selected || false}
                    multiSelected={row.multiSelected}
                    searchQuery={search}
                    onAlbumClick={() => handleAlbumClick(row.album)}
                    onMultiSelect={() => handleMultiSelect(row.album)}
                  />
                {/if}
              {/each}
            </div>
          {/if}
        </div>
        {#if multiSelectActive}
          <Button size="small" shape="round" fullWidth onclick={handleMultiSubmit}
            >{$t('add_to_albums_count', { values: { count: multiSelectedAlbumIds.length } })}</Button
          >
        {/if}
      {/if}{/if}
  </ModalBody>
  <ModalFooter
    >{#if selectedItemsCount === undefined || (category !== null && !directory.isError)}
      <div class="flex w-full justify-around">
        <div class="flex gap-4">
          <div class="flex place-items-center gap-1">
            <span class="rounded-sm bg-gray-300 p-1 dark:bg-gray-500">
              <Icon icon={mdiKeyboardReturn} size="1rem" />
            </span>
            <Text size="tiny">{$t('to_select')}</Text>
          </div>
          <div class="flex place-items-center gap-1">
            <span class="rounded-sm bg-gray-300 p-1 dark:bg-gray-500">
              <Text size="tiny">CTRL</Text>
            </span>
            <Text size="tiny">{$t('to_multi_select')}</Text>
          </div>
        </div>
      </div>
    {/if}</ModalFooter
  >
</Modal>
