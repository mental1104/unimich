<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { exploreTopics } from '#lib/queries/collection.query.ts';
  import { Route } from '#lib/route.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { themeGroups } from '#lib/utils/explore-themes.ts';
  import { pageReturn } from '#lib/utils/page-return.ts';
  import { Icon } from '@immich/ui';
  import { mdiApps, mdiArrowLeft, mdiGrid } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import FramingGallery from './FramingGallery.svelte';
  import PortraitGallery from './PortraitGallery.svelte';

  const back = pageReturn(() => Route.explore(), 'theme-return');
  function randomSeed() {
    return crypto.getRandomValues(new Uint32Array(1))[0];
  }
  const selected = $derived(page.url.searchParams.get('theme'));
  const topics = createQuery(
    () => ({
      queryKey: ['explore-topics', authManager.user.id],
      queryFn: ({ signal }) => exploreTopics(0, signal),
      enabled: !!selected?.startsWith('semantic:'),
      staleTime: 60_000,
      retry: false,
    }),
    () => queryClient,
  );
  const theme = $derived.by(() => {
    if (selected?.startsWith('semantic:')) {
      const entry = topics.data?.themes[selected];
      return { id: selected, name: entry ? ($lang.startsWith('zh') ? entry.zh : entry.en) : $t('search') };
    }
    return themeGroups.find((item) => item.name === selected);
  });
  const topic = $derived(theme?.id === 'snow' || theme?.id === 'portrait' ? theme.id : undefined);
  const review = $derived(topic && page.url.searchParams.get('review') === '1');
  // 只在进入专题时确定顺序。大图切换、关闭和复盘切换均不改变首张或种子。
  const themeId = $derived(theme?.id);
  const explore = $derived(
    themeId && { theme: themeId, seed: randomSeed(), anchor: untrack(() => page.params.assetId) },
  );
</script>

<UserPageLayout title={theme?.id === 'all' ? $t('explore_all_photos') : (theme?.name ?? $t('search'))} truncateTitle>
  {#snippet buttons()}
    {#if selected}
      <div class="flex shrink-0 items-center gap-1 text-sm text-primary">
        <a
          href={Route.explore()}
          onclick={(event) => {
            if (!event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey && event.button === 0) {
              event.preventDefault();
              void back();
            }
          }}
          aria-label={$t('explore')}
          class="flex items-center gap-1 rounded-full px-3 py-2 hover:bg-subtle"
        >
          <Icon icon={mdiArrowLeft} size="20" /><span class="hidden sm:inline">{$t('explore')}</span>
        </a>
        {#if topic && theme}
          <a
            href={Route.themeSearch(theme.name) + (review ? '' : '&review=1')}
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
  {:else}
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {/if}
</UserPageLayout>
