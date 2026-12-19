<script lang="ts">
  import AlbumCard from '#lib/components/album-page/AlbumCard.svelte';
  import Portal from '#lib/elements/Portal.svelte';
  import { Route } from '#lib/route.ts';
  import { moveAlbumAction, timelineExclusionAction } from '#lib/services/album-group.service.ts';
  import { getAlbumActions, isAlbumEditor } from '#lib/services/album.service.ts';
  import { albumViewSettings } from '#lib/stores/preferences.store.ts';
  import { withAlbumScope } from '#lib/utils/album-navigation.ts';
  import {
    isAlbumGroupCollapsed,
    toggleAlbumGroupCollapsing,
    type AlbumGroup,
    type SmartAlbum,
  } from '#lib/utils/album-utils.ts';
  import type { MoveCard } from '#lib/utils/card-order.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Checkbox, Icon, menuManager, type ActionItem } from '@immich/ui';
  import { mdiChevronRight } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import { flip } from 'svelte/animate';
  import { slide } from 'svelte/transition';
  import { page } from '$app/state';

  type Props = {
    exclusions?: ReadonlySet<string>;
    groupDrag?: boolean;
    onMove?: MoveCard;
    smartCard?: Snippet<[SmartAlbum]>;

    albums: (AlbumResponseDto | SmartAlbum)[];
    group?: AlbumGroup | undefined;
    showOwner?: boolean;
    showDateRange?: boolean;
    showItemCount?: boolean;
    selectionMode?: boolean;
    selectedAlbumIds?: string[];
    onAlbumSelect?: (albumId: string) => void;
    compact?: boolean;
    coversOnly?: boolean;
  };

  const {
    onMove,
    exclusions,
    groupDrag = false,
    smartCard,
    albums,
    group = undefined,
    showOwner = false,
    showDateRange = false,
    showItemCount = false,
    selectionMode = false,
    selectedAlbumIds = [],
    onAlbumSelect,
    compact = false,
    coversOnly = false,
  }: Props = $props();

  // 只有同一批卡片重新排序时才播放位移动画。增减卡片的筛选直接展示最终位置。
  let previousIds = new Set<string>();
  let animateOrder = $state(false);
  $effect.pre(() => {
    if (!compact) return;
    animateOrder = previousIds.size === albums.length && albums.every(({ id }) => previousIds.has(id));
    previousIds = new Set(albums.map(({ id }) => id));
  });

  let isCollapsed = $derived(!!group && isAlbumGroupCollapsed($albumViewSettings, group.id));
  let iconRotation = $derived(isCollapsed ? 'rotate-0' : 'rotate-90');
  let contextMenuAnchor: HTMLDivElement | undefined = $state();

  const oncontextmenu = async (event: MouseEvent, items: ActionItem[]) => {
    event.preventDefault();
    contextMenuAnchor?.setAttribute('style', `left: ${event.x}px; top: ${event.y}px;`);
    await menuManager.show({
      target: contextMenuAnchor ?? (event.currentTarget as HTMLElement),
      items,
    });
  };
</script>

<Portal>
  <div bind:this={contextMenuAnchor} class="absolute"></div>
</Portal>

{#if group}
  <div class="grid">
    <button
      type="button"
      onclick={() => toggleAlbumGroupCollapsing(group.id)}
      class="mt-2 w-full cursor-pointer rounded-md py-2 pe-2 text-start transition-colors hover:bg-subtle hover:text-primary dark:text-immich-dark-fg dark:hover:bg-immich-dark-gray"
      aria-expanded={!isCollapsed}
    >
      <Icon icon={mdiChevronRight} size="24" class="-mt-2.5 inline-block transition-all duration-250 {iconRotation}" />
      <span
        class={compact
          ? 'text-lg font-semibold text-black dark:text-white'
          : 'text-3xl font-bold text-black dark:text-white'}>{group.name}</span
      >
      <span class="ms-1.5">({$t('albums_count', { values: { count: albums.length } })})</span>
    </button>
    <hr class="dark:border-immich-dark-gray" />
  </div>
{/if}

<div class="mt-4">
  {#if !isCollapsed}
    <div
      data-order-section
      class={compact
        ? 'grid grid-cols-[repeat(auto-fill,minmax(min(100%,140px),1fr))] gap-3'
        : 'grid grid-auto-fill-56 gap-y-4'}
      transition:slide={{ duration: 300 }}
    >
      {#each albums as album, index (album.id)}
        <div
          draggable={onMove || (groupDrag && ('preset' in album || isAlbumEditor(album))) ? true : undefined}
          data-group-album-id={groupDrag && ('preset' in album || isAlbumEditor(album)) ? album.id : undefined}
          data-order-id={onMove ? album.id : undefined}
          class="relative h-fit"
          class:cursor-grab={!!onMove}
          animate:flip={{ duration: !compact || animateOrder ? 400 : 0 }}
        >
          {#if 'preset' in album}{@render smartCard?.(album)}{:else}
            {const { Edit, Share, Download, Leave, Delete } = $derived(getAlbumActions($t, album))}
            {const items = $derived([
              Edit,
              moveAlbumAction($t, album),
              timelineExclusionAction($t, album.id, exclusions),
              Share,
              Download,
              Leave,
              Delete,
            ])}
            {#if selectionMode && isAlbumEditor(album)}
              <div class="absolute top-7 left-7 z-10 rounded-md bg-white/90 p-1 dark:bg-immich-dark-gray/90">
                <Checkbox
                  id="select-album-{album.id}"
                  checked={selectedAlbumIds.includes(album.id)}
                  aria-label={$t('select_album_named', { values: { album: album.albumName } })}
                  onclick={(event) => event.stopPropagation()}
                  onCheckedChange={() => onAlbumSelect?.(album.id)}
                />
              </div>
            {/if}
            <a
              data-sveltekit-preload-data={selectionMode ? 'off' : 'hover'}
              href={withAlbumScope(Route.viewAlbum(album), page.shallow?.url ?? page.url)}
              class="block h-fit rounded-xl focus-visible:outline-2 focus-visible:outline-primary"
              aria-label={album.albumName || $t('unnamed_album')}
              onclick={(event) => {
                if (selectionMode && isAlbumEditor(album)) {
                  event.preventDefault();
                  onAlbumSelect?.(album.id);
                }
              }}
              oncontextmenu={(event) => oncontextmenu(event, items)}
            >
              <AlbumCard
                excluded={exclusions?.has(album.id)}
                {album}
                {showOwner}
                {showDateRange}
                {showItemCount}
                preload={index < 20}
                contextMenuItems={items}
                {compact}
                {coversOnly}
              />
            </a>{/if}
        </div>
      {/each}
    </div>
  {/if}
</div>
