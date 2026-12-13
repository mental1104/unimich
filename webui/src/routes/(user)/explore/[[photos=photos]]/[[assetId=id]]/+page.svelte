<script lang="ts">
  import AlbumCover from '#lib/components/album-page/AlbumCover.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { getExploreThemesQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import type { PageData } from './$types';

  let { data }: { data: PageData } = $props();
  const query = createQuery(getExploreThemesQuery, () => queryClient);
  const themes = $derived(query.data ?? []);
  const selected = $derived(page.url.searchParams.get('theme'));
  const theme = $derived(themes.find((item) => item.albumName === selected));
</script>

<UserPageLayout title={theme?.albumName ?? data.meta.title}>
  {#snippet buttons()}
    {#if selected}
      <a href={Route.explore()} class="flex items-center gap-2 rounded-full px-4 py-2 text-primary hover:bg-subtle">
        <Icon icon={mdiArrowLeft} size="20" />{$t('explore')}
      </a>
    {/if}
  {/snippet}
  {#if query.isPending}
    <div class="m-4 grid grid-cols-2 gap-4 lg:grid-cols-4" aria-busy="true">
      {#each Array.from({ length: 8 }) as _, i (i)}<div
          class="aspect-5/4 animate-pulse rounded-2xl bg-subtle"
        ></div>{/each}
    </div>
  {:else if query.isError}
    <div role="alert" class="p-6">
      {$t('error_loading_albums')}
      <button type="button" class="ms-3 text-primary" onclick={() => query.refetch()}>{$t('retry')}</button>
    </div>
  {:else if theme}
    {#key theme.id}
      <SearchResults embedded collection={{ albumIds: [theme.id] }} searchTerms={{}} />
    {/key}
  {:else if selected || themes.length === 0}
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {:else}
    <div class="mx-auto grid max-w-screen-2xl grid-cols-2 gap-3 p-2 md:gap-5 md:p-4 lg:grid-cols-4">
      {#each themes as item (item.id)}
        <a
          href={Route.explore() + '?theme=' + encodeURIComponent(item.albumName)}
          aria-label={item.albumName}
          class="group relative isolate aspect-5/4 overflow-hidden rounded-2xl bg-neutral-800 text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
        >
          <div
            class="absolute inset-0 motion-safe:transition-transform motion-safe:duration-500 motion-safe:group-hover:scale-105"
          >
            <AlbumCover album={item} class="rounded-none" />
          </div>
          <div
            class="absolute inset-0 flex flex-col justify-end bg-linear-to-t from-black/85 via-black/10 to-transparent p-4 md:p-6"
          >
            <h2 class="text-lg font-semibold md:text-2xl">{item.albumName}</h2>
            <p class="mt-1 text-sm text-white/85">{$t('collection_count', { values: { count: item.assetCount } })}</p>
          </div>
        </a>
      {/each}
    </div>
  {/if}
</UserPageLayout>
