<script lang="ts">
  import { reviewTopics } from '#lib/components/asset-viewer/photography.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import Discovery from './Discovery.svelte';
  import PhotographyInsights from './PhotographyInsights.svelte';
  import ReviewGallery from './ReviewGallery.svelte';
  import ReviewNav from './ReviewNav.svelte';

  const selected = $derived(page.url.searchParams.get('theme'));
  const analysis = $derived(selected === 'analysis');
  const discovery = $derived(selected === 'discovery');
  const review = $derived(reviewTopics.find((name) => name === selected));
</script>

<UserPageLayout title={review ? $t(`photography.${review}`) : $t('photography_research.entry')}>
  {#snippet buttons()}
    <a
      href={review || analysis || discovery ? Route.photography() : Route.explore()}
      class="flex items-center gap-2 rounded-full px-3 py-2 text-primary hover:bg-subtle"
    >
      <Icon icon={mdiArrowLeft} size="20" />{review || analysis || discovery
        ? $t('photography_research.entry')
        : $t('explore')}
    </a>
  {/snippet}
  {#if review || discovery}<ReviewNav active={analysis ? 'analysis' : review} />{/if}
  {#if review}
    {#key review + authManager.user.id}<ReviewGallery topic={review} />{/key}
  {:else if !discovery}
    {#key authManager.user.id + page.url.search}<PhotographyInsights portrait={!analysis} />{/key}
  {:else}
    {#key authManager.user.id}<Discovery />{/key}
  {/if}
  {#if !review && !analysis && !discovery}<div class="mx-auto max-w-[1280px] px-4 pb-8">
      <a class="text-sm text-primary" data-testid="review-analysis" href={Route.photography('analysis')}
        >{$t('photoStudy.archive')} →</a
      >
    </div>{/if}
</UserPageLayout>
