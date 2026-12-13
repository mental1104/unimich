<script lang="ts">
  import RatingFilter, { selectedRatings } from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import type { PageData } from './$types';

  let { data }: { data: PageData } = $props();
  const preferences = $derived(browsePreferences('pending'));
  let ratings = $derived(preferences.ratings());
</script>

<UserPageLayout title={data.meta.title} truncateTitle>
  {#snippet buttons()}
    <RatingFilter {ratings} onchange={(next) => (ratings = preferences.saveRatings(next))} />
  {/snippet}
  {#key ratings}
    <SearchResults embedded collection={{ ratings: selectedRatings(ratings) }} searchTerms={{}} />
  {/key}
</UserPageLayout>
