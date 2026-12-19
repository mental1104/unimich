<script lang="ts">
  import AlbumTableHeader from '#lib/components/album-page/AlbumsTableHeader.svelte';
  import AlbumTableRow from '#lib/components/album-page/AlbumsTableRow.svelte';
  import { AlbumGroupBy, albumViewSettings } from '#lib/stores/preferences.store.ts';
  import type { albumSections } from '#lib/utils/album-directory.ts';
  import {
    isAlbumGroupCollapsed,
    sortOptionsMetadata,
    toggleAlbumGroupCollapsing,
    type AlbumGroup,
    type SmartAlbum,
  } from '#lib/utils/album-utils.ts';
  import { cardReorder, type MoveCard } from '#lib/utils/card-order.ts';
  import { Icon } from '@immich/ui';
  import { mdiChevronRight } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import { slide } from 'svelte/transition';

  type Props = {
    exclusions?: ReadonlySet<string>;
    groupDrag?: boolean;
    onMove?: MoveCard;
    smartCard?: Snippet<[SmartAlbum]>;
    sections: ReturnType<typeof albumSections>;
    sectionHeading: Snippet<[string]>;
    groupedAlbums: AlbumGroup[];
    albumGroupOption?: string;
    selectionMode?: boolean;
    selectedAlbumIds?: string[];
    onAlbumSelect?: (albumId: string) => void;
  };

  const {
    onMove,
    exclusions,
    groupDrag = false,
    smartCard,
    sections,
    sectionHeading,
    groupedAlbums,
    albumGroupOption = AlbumGroupBy.None,
    selectionMode = false,
    selectedAlbumIds = [],
    onAlbumSelect,
  }: Props = $props();
</script>

<table use:cardReorder={onMove} class="mt-2 w-full text-start">
  <thead
    class="mb-4 flex h-12 w-full rounded-md border bg-gray-50 text-primary dark:border-immich-dark-gray dark:bg-immich-dark-gray"
  >
    <tr class="flex w-full place-items-center p-2 md:p-5">
      {#each sortOptionsMetadata as option, index (index)}
        <AlbumTableHeader {option} />
      {/each}
    </tr>
  </thead>
  {#if albumGroupOption === AlbumGroupBy.None}
    {#each sections as section (section.heading)}
      {#if section.heading}
        <tbody class="block w-full"
          ><tr class="block"><th class="block pb-2" scope="rowgroup">{@render sectionHeading(section.heading)}</th></tr
          ></tbody
        >
      {/if}
      <tbody
        data-order-section
        class="block w-full overflow-y-auto rounded-md border dark:border-immich-dark-gray dark:text-immich-dark-fg"
      >
        {#each section.albums as album (album.id)}
          {#if 'preset' in album}<tr
              draggable={onMove || groupDrag ? true : undefined}
              data-group-album-id={groupDrag ? album.id : undefined}
              data-order-id={onMove ? album.id : undefined}
              class="block w-full"><td class="block w-full">{@render smartCard?.(album)}</td></tr
            >{:else}
            <AlbumTableRow
              {exclusions}
              {groupDrag}
              reorderable={!!onMove}
              {album}
              {selectionMode}
              {selectedAlbumIds}
              {onAlbumSelect}
            />{/if}
        {/each}
      </tbody>
    {/each}
  {:else}
    {#each groupedAlbums as albumGroup (albumGroup.id)}
      {const isCollapsed = $derived(isAlbumGroupCollapsed($albumViewSettings, albumGroup.id))}
      {const iconRotation = $derived(isCollapsed ? 'rotate-0' : 'rotate-90')}
      <tbody
        class="mt-4 block w-full overflow-y-auto rounded-md border dark:border-immich-dark-gray dark:text-immich-dark-fg"
      >
        <tr
          class="flex w-full place-items-center p-2 md:py-3 md:ps-5 md:pe-5"
          onclick={() => toggleAlbumGroupCollapsing(albumGroup.id)}
          aria-expanded={!isCollapsed}
        >
          <td class="text-md -mb-1 text-start">
            <Icon
              icon={mdiChevronRight}
              size="20"
              class="-mt-2 inline-block transition-all duration-250 {iconRotation}"
            />
            <span class="text-2xl font-bold">{albumGroup.name}</span>
            <span class="ms-1.5">
              ({$t('albums_count', { values: { count: albumGroup.albums.length } })})
            </span>
          </td>
        </tr>
      </tbody>
      {#if !isCollapsed}
        <tbody
          class="mt-4 block w-full overflow-y-auto rounded-md border dark:border-immich-dark-gray dark:text-immich-dark-fg"
          transition:slide={{ duration: 300 }}
        >
          {#each albumGroup.albums as album (album.id)}
            <AlbumTableRow {exclusions} {groupDrag} {album} {selectionMode} {selectedAlbumIds} {onAlbumSelect} />
          {/each}
        </tbody>
      {/if}
    {/each}
  {/if}
</table>

<style>
  table :global([data-insert-side='before']) {
    box-shadow: inset 0 3px var(--color-immich-primary);
  }
  table :global([data-insert-side='after']) {
    box-shadow: inset 0 -3px var(--color-immich-primary);
  }
</style>
