<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { exploreTopics } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { Icon } from '@immich/ui';
  import { mdiApps, mdiArrowLeft, mdiGrid, mdiShuffle } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { shuffle } from 'lodash-es';
  import { untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import FramingGallery from '../../../photography/FramingGallery.svelte';
  import PhotographyCover from '../../../photography/PhotographyCover.svelte';
  import type { PageData } from './$types';
  import ExploreThemeCover from './ExploreThemeCover.svelte';
  import PortraitGallery from './PortraitGallery.svelte';

  let { data }: { data: PageData } = $props();
  function randomSeed() {
    return crypto.getRandomValues(new Uint32Array(1))[0];
  }
  const layout = [
    { id: 'all', name: 'all', shape: 'hero' },
    { id: 'night', name: '城市夜色', shape: 'tile' },
    { id: 'portrait', name: '人像照片', shape: 'tile' },
    { id: 'mountains', name: '山川', shape: 'portrait' },
    { id: 'snow', name: '雪山', shape: 'tile' },
    { id: 'plants', name: '花草植物', shape: 'tile' },
    { id: 'water', name: '江河湖海', shape: 'wide' },
    { id: 'animals', name: '动物与飞鸟', shape: 'tile' },
    { id: 'architecture', name: '建筑与古迹', shape: 'tile' },
    { id: 'food', name: '美食与餐桌', shape: 'tile' },
  ] as const;
  const selected = $derived(page.url.searchParams.get('theme'));
  const semantic = $derived(selected?.startsWith('semantic:') ? selected : undefined);
  const topics = createQuery(
    () => ({
      queryKey: ['explore-topics', authManager.user.id, !selected],
      enabled: !selected || !!semantic,
      queryFn: async ({ signal }) => {
        const { themes } = await exploreTopics(randomSeed(), signal);
        return shuffle(Object.entries(themes));
      },
      retry: false,
      gcTime: 0,
      refetchOnWindowFocus: false,
    }),
    () => queryClient,
  );
  const label = (item: { zh: string; en: string }) => ($lang.startsWith('zh') ? item.zh : item.en);
  const current = $derived(topics.data?.find(([key]) => key === semantic)?.[1]);
  const theme = $derived(layout.find((item) => item.name === selected));
  const themeId = $derived(semantic ?? theme?.id);
  const topic = $derived(theme?.id === 'snow' || theme?.id === 'portrait' ? theme.id : undefined);
  const review = $derived(topic && page.url.searchParams.get('review') === '1');
  // 只在进入专题时确定顺序。大图切换、关闭和复盘切换均不改变首张或种子。
  const explore = $derived(
    themeId && { theme: themeId, seed: randomSeed(), anchor: untrack(() => page.params.assetId) },
  );
</script>

<UserPageLayout
  title={theme?.id === 'all' ? $t('explore_all_photos') : current ? label(current) : (theme?.name ?? data.meta.title)}
  truncateTitle
>
  {#snippet buttons()}
    {#if selected}
      <div class="flex shrink-0 items-center gap-1 text-sm text-primary">
        <a
          href={Route.explore()}
          aria-label={$t('explore')}
          class="flex items-center gap-1 rounded-full px-3 py-2 hover:bg-subtle"
        >
          <Icon icon={mdiArrowLeft} size="20" /><span class="hidden sm:inline">{$t('explore')}</span>
        </a>
        {#if topic && theme}
          <a
            href={Route.explore(theme.name) + (review ? '' : '&review=1')}
            class="flex items-center gap-2 rounded-full bg-subtle px-3 py-2 hover:bg-primary/15"
          >
            <Icon icon={review ? mdiApps : mdiGrid} size="18" />{review
              ? $t('explore_browse')
              : $t('composition_review.title')}
          </a>
        {/if}
      </div>
    {/if}
  {/snippet}
  {#if themeId && explore}
    {#key themeId + authManager.user.id}
      {#if review && topic}
        <FramingGallery {topic} />
      {:else if themeId === 'portrait'}
        <PortraitGallery {explore} />
      {:else}
        <SearchResults embedded collection={{ explore }} searchTerms={{}} />
      {/if}
    {/key}
  {:else if !selected}
    <nav aria-label={$t('explore')} class="mx-auto max-w-[1500px] p-2 md:p-4">
      <PhotographyCover />
      <section class="mt-8 pb-10" data-testid="explore-topics">
        <div class="mb-4 flex items-center justify-between">
          <h2 class="text-2xl font-semibold tracking-tight">{$t('explore_photo_topics')}</h2>
          <button
            type="button"
            class="flex items-center gap-2 rounded-full bg-subtle px-4 py-2 text-sm text-primary hover:bg-primary/15"
            disabled={topics.isFetching}
            onclick={() => void topics.refetch()}
          >
            <Icon icon={mdiShuffle} size="18" />{topics.isError ? $t('retry') : $t('explore_shuffle_topics')}
          </button>
        </div>
        {#if topics.data?.length}
          <div class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6">
            {#each topics.data as [id, item], position (id)}
              <div class="group relative isolate aspect-5/4 overflow-hidden rounded-2xl bg-subtle">
                <ExploreThemeCover albumId={id} name={label(item)} ids={item.ids} {position} />
                <div
                  class="pointer-events-none absolute inset-x-0 bottom-0 flex items-end justify-between gap-1 bg-linear-to-t from-black/80 to-transparent px-4 pt-12 pb-3 text-white"
                >
                  <span class="text-lg font-semibold">{label(item)}</span><span class="pb-0.5 text-sm tabular-nums"
                    >{item.total}</span
                  >
                </div>
              </div>
            {/each}
          </div>
        {:else if topics.isPending}
          <div class="h-32 animate-pulse rounded-2xl bg-subtle"></div>
        {:else}
          <p class="py-6 text-subtle">{topics.isError ? $t('explore_topics_error') : $t('explore_topics_empty')}</p>
        {/if}
      </section>
    </nav>
  {:else}
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {/if}
</UserPageLayout>
