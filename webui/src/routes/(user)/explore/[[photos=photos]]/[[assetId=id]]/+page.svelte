<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiApps, mdiArrowLeft, mdiCameraOutline, mdiGrid } from '@mdi/js';
  import { untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import FramingGallery from '../../../photography/FramingGallery.svelte';
  import type { PageData } from './$types';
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
  {:else if !selected}
    <nav aria-label={$t('explore')} class="mx-auto grid max-w-[1500px] gap-4 p-2 md:grid-cols-2 xl:grid-cols-3">
      <a
        href={Route.photography()}
        data-testid="explore-photography"
        class="group flex min-h-40 flex-col items-start gap-3 rounded-2xl bg-subtle p-6 text-primary hover:bg-primary/10"
      >
        <Icon icon={mdiCameraOutline} size="32" />
        <h2 class="text-xl font-semibold">{$t('photography_research.entry')}</h2>
        <p class="text-sm text-slate-600 dark:text-slate-300">{$t('photography_research.entry_hint')}</p>
      </a>
    </nav>
  {:else}
    <p class="py-20 text-center text-subtle">{$t('nothing_here_yet')}</p>
  {/if}
</UserPageLayout>
