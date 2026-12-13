<script lang="ts">
  import RatingFilter, { defaultRatings, selectedRatings } from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import type { PageData } from './$types';

  let { data }: { data: PageData } = $props();
  let ratings = $state.raw(defaultRatings);
</script>

<UserPageLayout title={data.meta.title} truncateTitle>
  {#snippet buttons()}
    <RatingFilter {ratings} onchange={(next) => (ratings = next)} />
  {/snippet}
  {#key ratings}
    <SearchResults embedded collection={{ ratings: selectedRatings(ratings) }} searchTerms={{}} />
  {/key}
</UserPageLayout>
