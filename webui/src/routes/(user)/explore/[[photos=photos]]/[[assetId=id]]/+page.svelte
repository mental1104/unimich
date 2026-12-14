<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { exploreCovers } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import { Icon } from '@immich/ui';
  import { mdiApps, mdiArrowLeft, mdiCameraOutline, mdiGrid } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { throttle } from 'lodash-es';
  import { untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import FramingGallery from '../../../photography/FramingGallery.svelte';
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
  const theme = $derived(layout.find((item) => item.name === selected));
  const topic = $derived(theme?.id === 'snow' || theme?.id === 'portrait' ? theme.id : undefined);
  const review = $derived(topic && page.url.searchParams.get('review') === '1');
  // 只在进入专题时确定顺序。大图切换、关闭和复盘切换均不改变首张或种子。
  const explore = $derived(
    theme && { theme: theme.id, seed: randomSeed(), anchor: untrack(() => page.params.assetId) },
  );
  const homeSeed = randomSeed();
  const cover = createQuery(
    () => ({
      queryKey: ['explore-covers', authManager.user.id, homeSeed],
      enabled: !selected,
      queryFn: ({ signal }) => exploreCovers(homeSeed, signal),
      refetchOnMount: 'always' as const,
      refetchOnWindowFocus: 'always' as const,
      refetchInterval: 120_000,
      gcTime: 0,
    }),
    () => queryClient,
  );
  // 批量入库合并通知，打开主题后保持当前批次，不在查看大图时插入照片。
  $effect(() => {
    if (selected) return;
    const refresh = throttle(() => {
      void cover.refetch();
    }, 1500);
    const off = [
      websocketEvents.on('on_upload_success', refresh),
      websocketEvents.on('on_asset_trash', refresh),
      websocketEvents.on('on_asset_delete', refresh),
      websocketEvents.on('on_asset_update', refresh),
    ];
    return () => {
      refresh.cancel();
      for (const unsubscribe of off) unsubscribe();
    };
  });
  const themes = $derived(
    layout.flatMap((item) => {
      const result = cover.data?.themes[item.id];
      return result?.total
        ? { ...item, ...result, title: item.id === 'all' ? $t('explore_all_photos') : item.name }
        : [];
    }),
  );
</script>

<UserPageLayout title={theme?.id === 'all' ? $t('explore_all_photos') : (theme?.name ?? data.meta.title)} truncateTitle>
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
  {#if !selected}
    <a
      href={Route.photography()}
      class="mx-auto mb-4 flex max-w-[1500px] items-center gap-4 rounded-2xl bg-subtle p-5 text-primary hover:bg-primary/10"
    >
      <Icon icon={mdiCameraOutline} size="30" />
      <div>
        <h2 class="text-lg font-semibold">{$t('photography.title')}</h2>
        <p class="mt-1 text-sm text-subtle">
          {$t('photography.subjects')} · {$t('photography.lighting')} · {$t('photography.scenes')}
        </p>
      </div>
    </a>
  {/if}
  {#if theme && explore}
    {#key theme.id + authManager.user.id}
      {#if review && topic}
        <FramingGallery {topic} />
      {:else if theme.id === 'portrait'}
        <PortraitGallery {explore} />
      {:else}
        <SearchResults embedded collection={{ explore }} searchTerms={{}} />
      {/if}
    {/key}
  {:else if !selected && cover.isPending}
    <div class="m-4 grid grid-cols-2 gap-4 lg:grid-cols-3" aria-busy="true">
      {#each layout as item (item.id)}<div class="aspect-5/4 animate-pulse rounded-2xl bg-subtle"></div>{/each}
    </div>
  {:else if !selected && cover.isError && themes.length === 0}
    <div role="alert" class="p-6">
      {$t('loading_search_results_failed')}
      <a href={Route.explore('all')} class="ms-3 text-primary">{$t('explore_all_photos')}</a>
      <button type="button" class="ms-3 text-primary" onclick={() => cover.refetch()}>{$t('retry')}</button>
    </div>
  {:else if selected || themes.length === 0}
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {:else}
    <div class="explore-frame">
      {#if cover.data?.themesUnavailable || cover.isError}
        <div role="alert" class="mb-4 rounded-xl bg-subtle p-4 text-sm">
          {$t('explore_themes_unavailable')}
          <button
            type="button"
            disabled={cover.isFetching}
            class="ms-2 font-medium text-primary"
            onclick={() => cover.refetch()}>{$t('retry')}</button
          >
        </div>
      {/if}
      <div class="mosaic">
        {#each themes as item, position (item.id)}
          <div class="group relative isolate overflow-hidden rounded-2xl bg-neutral-800 text-white {item.shape}">
            {#if item.ids.length}
              <ExploreThemeCover albumId={item.id} name={item.title} ids={item.ids} {position} />
            {/if}
            <div class="caption pointer-events-none absolute inset-0 flex flex-col justify-end p-4 md:p-6">
              <h2 class="font-semibold tracking-wide">{item.title}</h2>
              <p class="mt-1 text-xs text-white/80 md:text-sm">
                {$t('collection_count', { values: { count: item.total } })}
              </p>
            </div>
            <a
              href={Route.explore(item.name)}
              aria-label={item.title + ' · ' + $t('view_all')}
              title={$t('view_all')}
              class="absolute rounded-2xl focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-white {item
                .ids.length > 0
                ? 'inset-e-2 top-2 md:inset-e-4 md:top-4'
                : 'inset-0 p-2 md:p-4'}"
            >
              <span
                class="ms-auto flex size-11 items-center justify-center rounded-full bg-black/50 text-white hover:bg-black/75"
              >
                <Icon icon={mdiApps} size="22" />
              </span>
            </a>
          </div>
        {/each}
      </div>
    </div>
  {/if}
</UserPageLayout>

<style>
  .explore-frame {
    container-type: inline-size;
    max-width: 1500px;
    margin: auto;
    padding: clamp(2px, 1vw, 16px);
  }
  .mosaic {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-auto-rows: 36cqw;
    grid-auto-flow: dense;
    gap: clamp(8px, 1.2cqw, 18px);
  }
  .hero,
  .wide {
    grid-column: span 2;
  }
  .hero {
    grid-row: span 2;
  }
  .caption {
    background: linear-gradient(0deg, rgb(0 0 0 / 76%), transparent 65%);
    text-shadow: 0 1px 6px rgb(0 0 0 / 35%);
  }
  h2 {
    font-size: clamp(1rem, 1.8cqw, 1.75rem);
  }
  .hero h2 {
    font-size: clamp(1.8rem, 3.3cqw, 3.4rem);
  }
  @container (min-width: 760px) {
    .mosaic {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      grid-auto-rows: 20cqw;
    }
    .portrait {
      grid-row: span 2;
    }
    .hero .caption {
      padding: 3cqw;
    }
  }
  @container (width < 760px) {
    .portrait {
      grid-row: span 2;
    }
    .wide {
      grid-column: span 1;
    }
  }
</style>
