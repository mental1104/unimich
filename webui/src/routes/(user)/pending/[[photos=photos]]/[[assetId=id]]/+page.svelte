<script lang="ts">
  import RatingFilter, { selectedRatings } from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout, { headerId } from '#lib/components/layouts/UserPageLayout.svelte';
  import PendingSuggestions from '#lib/components/search/PendingSuggestions.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { Route } from '#lib/route.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft, mdiImageMultipleOutline, mdiViewGridPlusOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { snapshot } from '$app/navigation';
  import type { PageData } from './$types';

  let { data }: { data: PageData } = $props();
  let groups = $state(false);
  snapshot({
    id: 'pending-view',
    capture: () => groups,
    restore: (value) => {
      groups = value;
    },
  });
  let busy = $state(false);
  const preferences = $derived(browsePreferences('pending'));
  let ratings = $derived(preferences.ratings());
</script>

<UserPageLayout title={data.meta.title} truncateTitle>
  {#snippet titleContent()}
    <a
      href={Route.explore()}
      aria-label={$t('explore')}
      title={$t('explore')}
      class="grid size-10 shrink-0 place-items-center rounded-full hover:bg-subtle"
    >
      <Icon icon={mdiArrowLeft} size="20" />
    </a>
    <h1 id={headerId} class="truncate">{data.meta.title}</h1>
  {/snippet}
  {#snippet buttons()}
    <div class="flex items-center gap-1">
      <button
        type="button"
        class="flex h-10 shrink-0 items-center gap-1 rounded-full bg-gray-100 px-2 text-sm text-immich-primary sm:px-3 dark:bg-gray-800 dark:text-immich-dark-primary"
        aria-label={groups ? $t('all_photos') : $t('pending_groups')}
        title={groups ? $t('all_photos') : $t('pending_groups')}
        disabled={busy}
        onclick={() => (groups = !groups)}
      >
        <Icon icon={groups ? mdiImageMultipleOutline : mdiViewGridPlusOutline} size="18" />
        <span class="max-sm:sr-only">{groups ? $t('all_photos') : $t('pending_groups')}</span>
      </button>
      <fieldset disabled={busy}>
        <RatingFilter {ratings} onchange={(next) => (ratings = preferences.saveRatings(next))} />
      </fieldset>
    </div>
  {/snippet}
  {#key ratings}
    {#if groups}<PendingSuggestions ratings={selectedRatings(ratings)} bind:busy />{:else}
      <SearchResults embedded collection={{ ratings: selectedRatings(ratings) }} searchTerms={{}} />
    {/if}
  {/key}
</UserPageLayout>
