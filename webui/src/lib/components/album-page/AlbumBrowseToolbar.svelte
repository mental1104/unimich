<script lang="ts">
  import PhotoOrder from '#lib/components/timeline/PhotoOrder.svelte';
  import {
    getAlbumCategoriesQuery,
    saveTimelineExclusion,
    savingExclusions,
  } from '#lib/queries/album-category.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { AssetTypeEnum } from '@immich/sdk';
  import { Icon, IconButton } from '@immich/ui';
  import { mdiEyeOffOutline, mdiHeart, mdiHeartOutline, mdiRefresh } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import AlbumPhotoLayout from './AlbumPhotoLayout.svelte';
  import RatingFilter from './RatingFilter.svelte';
  import type { albumBrowse } from './album-browse.svelte.ts';

  let {
    children,
    hideFilters = false,
    browse,
    count,
    refresh,
    onchange,
  }: {
    children?: import('svelte').Snippet;
    hideFilters?: boolean;
    browse: ReturnType<typeof albumBrowse>;
    count?: number | undefined;
    refresh: () => void;
    onchange?: () => void;
  } = $props();
  const directory = createQuery(getAlbumCategoriesQuery, () => queryClient);
  const excluded = $derived(directory.data?.timelineExclusions?.includes(browse.id) ?? false);
  const saving = $derived(savingExclusions.has(browse.id));
  const active = $derived(browse.query.media || browse.query.favorites || browse.query.ratings);
  const button =
    'rounded-full px-3 text-sm font-medium hover:bg-immich-primary/10 aria-pressed:bg-immich-primary aria-pressed:text-white dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg';
</script>

<section
  aria-label={$t('album_asset_filters')}
  class="flex shrink-0 flex-wrap items-center justify-end gap-2 px-1 py-2"
>
  {#if children}
    <div class="me-auto flex flex-wrap items-center gap-x-2 px-1">
      {@render children()}
      {#if active && count !== undefined}<span class="text-sm text-gray-500 dark:text-gray-400"
          >{$t('album_filter_result_count', { values: { count } })}</span
        >{/if}
    </div>
  {/if}
  {#if !hideFilters}
    <div class="flex max-w-full flex-wrap items-center justify-end gap-2">
      {#if directory.isError}
        <button type="button" class={button} onclick={() => directory.refetch()}>{$t('retry')}</button>
      {:else}
        <button
          type="button"
          class={[button, 'flex h-10 items-center gap-1 bg-gray-100 disabled:opacity-50 dark:bg-gray-800']}
          aria-pressed={excluded}
          title={$t('album_exclude_hint')}
          disabled={saving || !directory.data}
          aria-busy={saving}
          onclick={() => saveTimelineExclusion(browse.id, !excluded)}
        >
          <Icon icon={mdiEyeOffOutline} size="18" />{saving
            ? $t('album_exclusion_saving')
            : excluded
              ? $t('album_excluded')
              : $t('album_exclude')}
        </button>
      {/if}
      <div class="contents">
        <div
          role="group"
          aria-label={$t('media_type')}
          class="flex items-center gap-0.5 rounded-full bg-gray-100 p-1 dark:bg-gray-800"
        >
          {#each [{ value: undefined, label: $t('all') }, { value: AssetTypeEnum.Image, label: $t('image') }, { value: AssetTypeEnum.Video, label: $t('video') }] as option (option.label)}
            <button
              class={[button, 'h-8']}
              type="button"
              aria-pressed={browse.query.media === option.value}
              onclick={() => {
                onchange?.();
                browse.setMedia(option.value);
              }}>{option.label}</button
            >
          {/each}
        </div>
        <button
          class={[button, 'flex h-10 items-center gap-1 bg-gray-100 dark:bg-gray-800']}
          type="button"
          aria-pressed={browse.query.favorites}
          onclick={() => {
            onchange?.();
            browse.toggleFavorites();
          }}
        >
          <Icon icon={browse.query.favorites ? mdiHeart : mdiHeartOutline} size="18" />{$t('album_filter_favorites')}
        </button>
      </div>
      <div class="flex max-w-full items-center gap-1 overflow-x-auto">
        <RatingFilter
          ratings={browse.ratings}
          onchange={(next) => {
            onchange?.();
            browse.setRatings(next);
          }}
        />
      </div>
      <div class="flex max-w-full items-center gap-1 overflow-x-auto">
        <PhotoOrder
          value={browse.sorting.value}
          onchange={(value) => {
            onchange?.();
            browse.sorting.select(value);
          }}
        />
        <AlbumPhotoLayout layout={browse.layout} />
        <IconButton icon={mdiRefresh} aria-label={$t('refresh')} size="small" variant="ghost" onclick={refresh} />
      </div>
    </div>
  {/if}
</section>
