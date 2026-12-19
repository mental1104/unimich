<script lang="ts">
  import AlbumCountBadge from '#lib/components/album-page/AlbumCountBadge.svelte';
  import AlbumExclusionStatus from '#lib/components/album-page/AlbumExclusionStatus.svelte';
  import AlbumShareBadge from '#lib/components/album-page/AlbumShareBadge.svelte';
  import ImageThumbnail from '#lib/components/assets/thumbnail/ImageThumbnail.svelte';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { getSmartAlbumCountQuery } from '#lib/queries/album-sort.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import {
    getSearchPresetCoverQuery,
    type SearchPreset,
    type SearchPresetFolder,
  } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { moveAlbumAction, timelineExclusionAction } from '#lib/services/album-group.service.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { withAlbumScope } from '#lib/utils/album-navigation.ts';
  import { getSearchConditionAtoms } from '#lib/utils/search-presets.ts';
  import { AssetMediaSize, type AlbumResponseDto } from '@immich/sdk';
  import { Checkbox, ContextMenuButton, Icon, menuManager, modalManager, type ActionItem } from '@immich/ui';
  import { mdiImageAutoAdjust, mdiImageOutline, mdiPencilOutline, mdiRefresh } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  let {
    exclusions,
    preset,
    sharedAlbum,
    folders,
    groupNames = [],
    list,
    coversOnly,
    selecting = false,
    selected = false,
    toggle,
  }: {
    exclusions?: ReadonlySet<string>;
    preset: SearchPreset;
    sharedAlbum?: AlbumResponseDto;
    folders: SearchPresetFolder[];
    groupNames?: string[];
    list: boolean;
    coversOnly: boolean;
    selecting?: boolean;
    selected?: boolean;
    toggle: () => void;
  } = $props();
  const items = $derived<ActionItem[]>([
    {
      title: $t('saved_searches_edit'),
      icon: mdiPencilOutline,
      onAction: () => modalManager.show(SavedSearchEditor, { preset, folders, groupNames }),
    },
    {
      title: $t('saved_searches_select_cover'),
      icon: mdiImageOutline,
      onAction: () =>
        goto(
          withAlbumScope(Route.savedSearches({ ruleId: preset.id }) + '&selectCover=1', page.shallow?.url ?? page.url),
        ),
    },
    moveAlbumAction($t, preset.id),
    timelineExclusionAction($t, 'smart:' + preset.id, exclusions),
  ]);
  let element: HTMLElement;
  let visible = $state(false);
  const atoms = $derived(getSearchConditionAtoms(preset.conditions, $t));
  onMount(() => {
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          visible = true;
          observer.disconnect();
        }
      },
      { rootMargin: '300px' },
    );
    observer.observe(element);
    return () => observer.disconnect();
  });
  const cover = createQuery(
    () => ({ ...getSearchPresetCoverQuery(preset), enabled: visible }),
    () => queryClient,
  );
  const total = createQuery(
    () => ({ ...getSmartAlbumCountQuery(preset), enabled: visible && !list }),
    () => queryClient,
  );
  const coverId = $derived(cover.data);
</script>

<article
  bind:this={element}
  class="group relative min-w-0 rounded-2xl border border-transparent p-1 hover:border-gray-200 hover:bg-gray-100 dark:hover:border-gray-800 dark:hover:bg-gray-900"
  class:border-primary={selected}
  data-testid="smart-album-card"
>
  <a
    data-sveltekit-preload-data={selecting ? 'off' : 'hover'}
    href={withAlbumScope(Route.savedSearches({ ruleId: preset.id }), page.shallow?.url ?? page.url)}
    aria-label={preset.name}
    class={list ? 'flex items-center gap-3 pe-12' : 'block rounded-xl'}
    onclick={(event) => {
      if (selecting) {
        event.preventDefault();
        toggle();
      }
    }}
    oncontextmenu={(event) => {
      event.preventDefault();
      void menuManager.show({ target: event.currentTarget, items });
    }}
  >
    <div
      class="relative overflow-hidden rounded-xl bg-black/5 dark:bg-white/5 {list
        ? 'size-16 shrink-0'
        : 'aspect-square'}"
    >
      {#if coverId}
        {#key coverId}<ImageThumbnail
            url={getAssetMediaUrl({ id: coverId, size: AssetMediaSize.Thumbnail })}
            altText={preset.name}
            widthStyle="100%"
            heightStyle="100%"
            preload={false}
          />{/key}
      {:else}<div class="flex h-full items-center justify-center opacity-40">
          <Icon icon={mdiImageOutline} size="32" />{#if cover.isSuccess && !list}<span class="text-xs"
              >{$t('no_results')}</span
            >{/if}
        </div>{/if}
      <span title={$t('saved_searches')} class="absolute inset-s-2 top-2 rounded-full bg-black/55 p-1 text-white"
        ><Icon icon={mdiImageAutoAdjust} size="16" /></span
      >
    </div>
    <div
      class={list
        ? 'min-w-0'
        : coversOnly
          ? 'pointer-events-none absolute inset-x-1 bottom-1 flex items-center gap-1.5 rounded-b-xl bg-linear-to-t from-black/80 to-transparent p-3 text-white'
          : 'mt-2 px-1 pb-1'}
    >
      {#if coversOnly && !list && sharedAlbum?.shared}<AlbumShareBadge album={sharedAlbum} />{/if}
      <h3 class="line-clamp-2 min-w-0 text-sm font-semibold wrap-break-word" title={preset.name}>
        <AlbumExclusionStatus
          albumKey={'smart:' + preset.id}
          excluded={exclusions?.has('smart:' + preset.id) ?? false}
        />{preset.name}
      </h3>
      {#if !coversOnly || list}<p
          class="line-clamp-2 text-xs wrap-break-word opacity-70"
          title={atoms.map((a) => a.label).join(' · ')}
        >
          {atoms.map((a) => a.label).join(' · ')}
        </p>{/if}
    </div>
  </a>
  <div class="absolute inset-e-2 top-2 flex items-start gap-1">
    {#if selecting}<Checkbox
        id={'select-smart-' + preset.id}
        checked={selected}
        aria-label={$t('select_album_named', { values: { album: preset.name } })}
        onCheckedChange={toggle}
      />
    {:else}<div class="opacity-100 group-hover:opacity-100 focus-within:opacity-100 md:opacity-0">
        <ContextMenuButton
          translations={{ open_menu: $t('show_album_options') }}
          position="top-left"
          variant="filled"
          {items}
        />
      </div>{/if}
    {#if !list && total.data !== undefined}<AlbumCountBadge count={total.data} />{/if}
  </div>
  {#if cover.isError}<button
      type="button"
      class="absolute inset-s-2 bottom-2 rounded-lg bg-white p-1 text-xs text-primary dark:bg-immich-dark-gray"
      onclick={() => cover.refetch()}><Icon icon={mdiRefresh} size="14" />{$t('retry')}</button
    >{/if}
</article>
