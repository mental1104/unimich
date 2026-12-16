<script lang="ts">
  import { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
  import { reviewTopics } from '#lib/components/asset-viewer/photography.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { Route } from '#lib/route.ts';
  import { pageReturn } from '#lib/utils/page-return.ts';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import PhotographyResearch from '../../../photography/PhotographyResearch.svelte';
  import type { PageProps } from './$types';
  import ReviewGallery from './ReviewGallery.svelte';
  import ThemeResults from './ThemeResults.svelte';

  const returnToStudy = pageReturn(() => Route.photography(), 'study-return');
  const review = $derived(reviewTopics.find((name) => name === page.url.searchParams.get('reviewTopic')));

  let { data }: PageProps = $props();
  const scope = $derived.by(() => {
    const current = data.scope;
    if (!current) return;
    const browse = current.preset
      ? albumBrowse('smart:' + current.preset.id, current.preset.conditions)
      : albumBrowse(current.albumId);
    return { ...current, browse: browse.query };
  });
</script>

{#if data.photography}
  <UserPageLayout title={$t('search') + ' · ' + $t('photography_research.title')}>
    <button type="button" class="mb-3 px-3 py-2 text-primary" onclick={returnToStudy}>← {$t('go_back')}</button>
    {#key page.url.search}<PhotographyResearch search={data.photography} />{/key}
  </UserPageLayout>
{:else if review}
  <UserPageLayout title={$t('search') + ' · ' + $t(`photography.${review}`)}
    ><button type="button" class="mb-3 px-3 py-2 text-primary" onclick={returnToStudy}>← {$t('go_back')}</button
    >{#key review}<ReviewGallery topic={review} />{/key}</UserPageLayout
  >
{:else if page.url.searchParams.has('theme')}<ThemeResults />
{:else}<div class="h-dvh immich-scrollbar overflow-y-auto overscroll-contain"><SearchResults {scope} /></div>
{/if}
