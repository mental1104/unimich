<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { exploreTopics } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import {
    mdiArrowRight,
    mdiChevronLeft,
    mdiChevronRight,
    mdiChevronUp,
    mdiInboxArrowDownOutline,
    mdiShuffle,
  } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { shuffle } from 'lodash-es';
  import { t } from 'svelte-i18n';
  import ExploreStories from './ExploreStories.svelte';

  const batch = 8;
  const featured = ['golden_sunlit_snow_peaks', 'lake', 'forest', 'milky_way'];
  const topics = createQuery(
    () => ({
      queryKey: ['explore-home', authManager.user.id],
      queryFn: async ({ signal }) => {
        const { themes } = await exploreTopics(crypto.getRandomValues(new Uint32Array(1))[0], signal);
        return shuffle(
          Object.entries(themes)
            .filter(([, item]) => item.total > 0 && item.ids.length > 0)
            .map(([id, item]) => ({ ...item, id })),
        );
      },
      retry: false,
      gcTime: 0,
      refetchOnWindowFocus: false,
    }),
    () => queryClient,
  );
  const items = $derived(topics.data ?? []);
  const slides = $derived.by(() => {
    const landscapes = items.filter((item) => item.id !== 'semantic:screenshot');
    const rank = (id: string) => featured.indexOf(id.slice('semantic:'.length));
    return landscapes
      .sort((a, b) => (rank(a.id) < 0 ? featured.length : rank(a.id)) - (rank(b.id) < 0 ? featured.length : rank(b.id)))
      .slice(0, 4);
  });
  let index = $state(0);
  const slide = $derived(slides[index] ?? slides[0]);
  let expanded = $state(false);
  let cards = $derived(items);
  const name = (item: { zh: string; en: string }) => ($lang.startsWith('zh') ? item.zh : item.en);

  function changeBatch() {
    // 优先展示上一批之外的主题。小图库和展开状态下也轮换封面。
    const rest = expanded ? [] : shuffle(cards.slice(batch));
    const previous = shuffle(expanded ? cards : cards.slice(0, batch));
    cards = [...rest, ...previous].map((item) => ({ ...item, ids: [...item.ids.slice(1), item.ids[0]] }));
  }
</script>

<div class="mx-auto max-w-[1514px] px-2 pt-2 pb-12 sm:px-5 lg:px-8 lg:pt-4">
  <div class="mb-4 flex flex-wrap items-center justify-between gap-2 lg:mb-5">
    <h1 class="text-2xl font-semibold tracking-tight lg:text-[28px]">{$t('explore')}</h1>
    <a
      href={Route.pendingAlbums()}
      class="flex items-center gap-2 rounded-full bg-primary/10 px-4 py-2.5 text-sm font-medium text-primary hover:bg-primary/15"
    >
      <Icon icon={mdiInboxArrowDownOutline} size="20" />{$t('pending_albums')}
    </a>
  </div>
  <section
    class="relative isolate h-[290px] overflow-hidden rounded-[22px] bg-linear-to-br from-slate-500 to-slate-950 text-white sm:h-[clamp(300px,26vw,414px)]"
  >
    {#if slide}
      {#key slide.id}
        <img
          class="absolute inset-0 -z-20 size-full object-cover"
          style:object-position={slide.id === 'semantic:golden_sunlit_snow_peaks' ? '50% 13%' : '50% 50%'}
          alt=""
          src={getAssetMediaUrl({ id: slide.ids[0], size: AssetMediaSize.Preview })}
          onerror={(event) => event.currentTarget.setAttribute('hidden', '')}
        />
      {/key}
    {/if}
    <div class="absolute inset-0 -z-10 bg-linear-to-r from-slate-950/70 to-transparent to-65%"></div>
    <div class="absolute inset-0 -z-10 bg-linear-to-t from-slate-950/55 to-transparent to-50%"></div>
    <div class="absolute bottom-[25%] left-5 pr-4 sm:bottom-[14%] sm:left-[4%]">
      <h2 class="text-[clamp(32px,3.2vw,50px)] font-semibold tracking-wide">{slide ? name(slide) : $t('explore')}</h2>
      <p class="mt-2 mb-5 text-sm text-white/95 sm:mb-6 sm:text-[15px]">{$t('studio.discover')}</p>
      <a
        href={slide ? Route.themeSearch(slide.id) : Route.explore('all')}
        data-testid="explore-rediscover"
        class="inline-flex items-center gap-4 rounded-full bg-white px-5 py-3 text-sm font-semibold text-slate-900 transition hover:shadow-lg motion-safe:hover:-translate-y-0.5"
      >
        {$t('view_all')}
        <Icon icon={mdiArrowRight} size="18" />
      </a>
    </div>
    {#if slide && slides.length > 1}
      <div class="absolute right-4 bottom-4 flex items-center gap-2 sm:right-6 sm:bottom-6">
        <span class="mr-2 text-xs tabular-nums text-shadow-sm sm:text-sm" aria-live="polite"
          >{name(slide)}&emsp;0{index + 1} / 0{slides.length}</span
        >
        {#each [-1, 1] as step (step)}
          <button
            type="button"
            class="grid size-9 place-items-center rounded-full border border-white/30 bg-white/15 backdrop-blur-md hover:bg-white/30"
            aria-label={step < 0 ? $t('previous') : $t('next')}
            onclick={() => (index = (index + step + slides.length) % slides.length)}
          >
            <Icon icon={step < 0 ? mdiChevronLeft : mdiChevronRight} size="20" />
          </button>
        {/each}
      </div>
    {/if}
  </section>
  <ExploreStories />
  <section class="mt-6 sm:mt-8" data-testid="explore-topics">
    <div class="mb-4 flex flex-wrap items-center gap-2 sm:gap-4">
      <h2 class="mr-auto text-xl font-semibold sm:text-2xl">{$t('explore_photo_topics')}</h2>
      {#if cards.length > 1 || cards[0]?.ids.length > 1}
        <button
          type="button"
          class="flex items-center gap-1 rounded-full bg-primary/10 px-3 py-2 text-sm font-medium text-primary hover:bg-primary/15"
          onclick={changeBatch}><Icon icon={mdiShuffle} size="18" />{$t('explore_shuffle_topics')}</button
        >
      {/if}
      {#if cards.length > batch}
        <button
          type="button"
          class="flex items-center gap-1 text-sm hover:text-primary"
          aria-expanded={expanded}
          onclick={() => (expanded = !expanded)}
          >{expanded ? $t('show_less') : $t('view_all')}<Icon
            icon={expanded ? mdiChevronUp : mdiChevronRight}
            size="18"
          /></button
        >
      {/if}
    </div>
    {#if topics.isError}
      <p role="alert">
        {$t('explore_topics_error')}
        <button type="button" class="text-primary" onclick={() => topics.refetch()}>{$t('retry')}</button>
      </p>
    {:else if topics.isPending || cards.length}
      <div class="grid grid-cols-2 gap-2.5 sm:grid-cols-3 sm:gap-3 lg:grid-cols-4 xl:gap-4">
        {#if topics.isPending}
          {#each Array.from({ length: batch }) as _, i (i)}<div
              class="aspect-[1.55] rounded-2xl bg-subtle motion-safe:animate-pulse"
            ></div>{/each}
        {/if}
        {#each cards.slice(0, expanded ? cards.length : batch) as item (item.id)}
          <a
            href={Route.themeSearch(item.id)}
            class="group relative isolate flex aspect-5/4 items-end justify-between overflow-hidden rounded-xl bg-slate-600 p-3 text-white sm:rounded-2xl xl:aspect-[1.55] xl:p-4"
          >
            {#key item.ids[0]}
              <img
                src={getAssetMediaUrl({ id: item.ids[0] })}
                alt=""
                loading="lazy"
                class="absolute inset-0 -z-20 size-full object-cover motion-safe:transition-transform motion-safe:duration-500 motion-safe:group-hover:scale-105"
                onerror={(event) => event.currentTarget.setAttribute('hidden', '')}
              />
            {/key}
            <div class="absolute inset-0 -z-10 bg-linear-to-t from-slate-950/80 to-transparent to-60%"></div>
            <span class="min-w-0 truncate font-semibold sm:text-lg">{name(item)}</span>
            <span class="mb-0.5 ml-1 max-w-1/2 truncate text-xs tabular-nums sm:text-sm"
              >{$t('photoStudy.photosCount', { values: { count: item.total.toLocaleString() } })}</span
            >
          </a>
        {/each}
      </div>
    {:else}
      <p class="text-subtle">{$t('explore_topics_empty')}</p>
    {/if}
  </section>
</div>
