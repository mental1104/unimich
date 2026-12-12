<script lang="ts">
  import ImageThumbnail from '#lib/components/assets/thumbnail/ImageThumbnail.svelte';
  import { queryClient } from '#lib/queries/client.ts';
  import { getSearchPresetCoverQuery, type SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { getSearchConditionAtoms } from '#lib/utils/search-presets.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiImageOutline, mdiRefresh } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';

  let { preset }: { preset: SearchPreset } = $props();
  let element: HTMLElement;
  let visible = $state(false);
  let brokenCover = $state<string>();
  const atoms = $derived(getSearchConditionAtoms(preset.conditions, $t));
  const custom = $derived(preset.coverAssetId && brokenCover !== preset.coverAssetId ? preset.coverAssetId : undefined);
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
  const latest = createQuery(
    () => ({ ...getSearchPresetCoverQuery(preset), enabled: visible && !custom }),
    () => queryClient,
  );
  const coverId = $derived(custom ?? latest.data);
</script>

<article
  bind:this={element}
  class="overflow-hidden rounded-2xl border border-black/10 bg-white shadow-sm dark:border-white/10 dark:bg-immich-dark-gray"
>
  <a href={Route.savedSearches({ ruleId: preset.id })} class="group block" aria-label={preset.name}>
    <div class="relative aspect-4/3 overflow-hidden bg-black/5 dark:bg-white/5">
      {#if coverId}
        {#key coverId}<ImageThumbnail
            url={getAssetMediaUrl({ id: coverId, size: AssetMediaSize.Thumbnail })}
            altText={preset.name}
            widthStyle="100%"
            heightStyle="100%"
            class="transition-transform group-hover:scale-105"
            preload={false}
            onComplete={(errored) => {
              if (errored && custom) brokenCover = custom;
            }}
          />{/key}
      {:else}
        <div class="flex h-full items-center justify-center opacity-30">
          <div class="text-center">
            <Icon icon={mdiImageOutline} size="48" />{#if latest.isSuccess}<p class="mt-2 text-xs">
                {$t('no_results')}
              </p>{/if}
          </div>
        </div>
      {/if}
      <span class="absolute right-3 bottom-3 rounded-full bg-black/55 px-2.5 py-1 text-xs text-white"
        >{$t(custom ? 'saved_searches_custom_cover' : 'saved_searches_latest_cover')}</span
      >
    </div>
    <div class="px-4 pt-4">
      <h3 class="truncate text-base font-semibold group-hover:text-primary">{preset.name}</h3>
    </div>
  </a>
  <div class="space-y-3 p-4 pt-2">
    <p class="text-xs font-medium opacity-50">{$t('saved_searches_match_all')}</p>
    <ul class="space-y-1.5 text-sm opacity-75">
      {#each atoms as atom (atom.id)}<li class="line-clamp-2 wrap-break-word" title={atom.label}>
          {atom.label}
        </li>{/each}
    </ul>
    {#if latest.isError && !custom}<button
        type="button"
        class="flex items-center gap-1 text-xs text-primary"
        onclick={() => latest.refetch()}><Icon icon={mdiRefresh} size="14" />{$t('retry')}</button
      >{/if}
  </div>
</article>
